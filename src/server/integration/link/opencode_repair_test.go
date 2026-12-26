package linktest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"google.golang.org/protobuf/proto"
)

type ocCall struct{ name, args string }

type ocSeen struct {
	model    string
	user     string
	users    []string
	results  []string
	tools    []string
	messages string
}

// ocModel is a stand-in of an OpenAI-compatible model server. The last user message picks a script.
type ocModel struct {
	server  *httptest.Server
	mu      sync.Mutex
	models  []string
	scripts map[string][]ocCall
	seen    []ocSeen
	// hook may answer the completion itself and then returns true.
	hook func(w http.ResponseWriter, r *http.Request, seen ocSeen) bool
}

func newOCModel() *ocModel {
	m := &ocModel{models: []string{"qwen", "other"}, scripts: map[string][]ocCall{}}
	m.server = httptest.NewServer(http.HandlerFunc(m.serve))
	return m
}

func (m *ocModel) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" && r.URL.Path == "/v1/models" {
		m.mu.Lock()
		defer m.mu.Unlock()
		var data []map[string]any
		for _, id := range m.models {
			data = append(data, map[string]any{"id": id, "context_length": 64000})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
		return
	}
	body, _ := io.ReadAll(r.Body)
	var req struct {
		Model    string
		Messages []struct {
			Role    string
			Content json.RawMessage
		}
		Tools []struct{ Function struct{ Name string } }
	}
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(400)
		return
	}
	s := ocSeen{model: req.Model, messages: string(body)}
	for _, msg := range req.Messages {
		switch msg.Role {
		case "user":
			s.user, s.results = string(msg.Content), nil
			s.users = append(s.users, s.user)
		case "tool":
			s.results = append(s.results, string(msg.Content))
		}
	}
	for _, tool := range req.Tools {
		s.tools = append(s.tools, tool.Function.Name)
	}
	m.mu.Lock()
	m.seen = append(m.seen, s)
	hook := m.hook
	var script []ocCall
	for name, calls := range m.scripts {
		if len(s.tools) > 0 && strings.Contains(s.user, "scn-"+name+";") {
			script = calls
		}
	}
	m.mu.Unlock()
	if hook != nil && hook(w, r, s) {
		return
	}
	if len(s.results) < len(script) {
		c := script[len(s.results)]
		m.reply(w, req.Model, map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"type": "function", "index": 0,
			"id": fmt.Sprintf("c%d-%d", len(s.users), len(s.results)), "function": map[string]string{"name": c.name, "arguments": c.args}}}}, "tool_calls")
		return
	}
	m.reply(w, req.Model, map[string]any{"role": "assistant", "content": "Finished."}, "stop")
}

func (m *ocModel) reply(w http.ResponseWriter, model string, delta map[string]any, finish string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, part := range []any{map[string]any{"index": 0, "delta": delta, "finish_reason": nil}, map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": finish}} {
		b, _ := json.Marshal(map[string]any{"id": "response", "object": "chat.completion.chunk", "created": 1, "model": model, "choices": []any{part}})
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
	io.WriteString(w, "data: [DONE]\n\n")
}

func (m *ocModel) snapshot() []ocSeen {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]ocSeen(nil), m.seen...)
}

// last returns the newest request whose last user message holds the text.
func (m *ocModel) last(text string) (found ocSeen) {
	for _, s := range m.snapshot() {
		if strings.Contains(s.user, text) && len(s.tools) > 0 {
			found = s
		}
	}
	return found
}

func ocReview(t *testing.T, m *ocModel, capabilities ...webv1.ModelCapability) (*filesFixture, map[string]*webv1.TeamModelProfile) {
	t.Helper()
	if os.Getenv("LGTM_TEST_OPENCODE_ARCHIVE") == "" {
		t.Skip("Set LGTM_TEST_OPENCODE_ARCHIVE to the pinned Linux package.")
	}
	f, _, _ := settingsInstallMachine(t, "opencode")
	receipt, err := harnessSettingsPage(f).InstallHarness(t.Context(), keyed(&webv1.InstallHarnessRequest{RunnerId: f.m.id, Harness: "opencode", LocalModelUrl: m.server.URL + "/v1"}))
	if err != nil {
		t.Fatal(err)
	}
	// Follow the install while the runner unpacks the archive. Check the
	// automatic inventory update separately once the install has ended.
	if end := installEnd(t, f, receipt.Msg.InstallId); end.State != webv1.HarnessInstallState_HARNESS_INSTALL_STATE_INSTALLED {
		t.Fatalf("OpenCode installation ended in state %v.", end.State)
	}
	waitInstalledHarness(t, f, "opencode", "1.19.6", "")
	waitInstalledChoice(t, f, "opencode")
	return f, ocApprove(t, f, capabilities...)
}

func ocView(t *testing.T, f *filesFixture) *webv1.ResolvedModelDefaults {
	t.Helper()
	service := lgtmv1connect.NewSettingsServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	ctx, cancel := fixtureContext(t, 10*time.Second)
	defer cancel()
	watch, err := service.WatchModelDefaults(ctx, connect.NewRequest(&webv1.WatchModelDefaultsRequest{Scope: &webv1.ModelDefaultsScope{Target: &webv1.ModelDefaultsScope_ServiceId{ServiceId: "service"}}}))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatal(watch.Err())
	}
	return watch.Msg().GetAll().GetViews()[0]
}

func ocApprove(t *testing.T, f *filesFixture, capabilities ...webv1.ModelCapability) map[string]*webv1.TeamModelProfile {
	t.Helper()
	service := lgtmv1connect.NewSettingsServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	scope := &webv1.ModelDefaultsScope{Target: &webv1.ModelDefaultsScope_ServiceId{ServiceId: "service"}}
	if len(capabilities) == 0 {
		capabilities = []webv1.ModelCapability{webv1.ModelCapability_MODEL_CAPABILITY_COORDINATES, webv1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE}
	}
	profiles := map[string]*webv1.TeamModelProfile{}
	for _, label := range []string{"qwen", "other"} {
		view := ocView(t, f)
		for _, p := range view.TeamModels {
			if p.Harness != "opencode" || p.Label != label {
				continue
			}
			p.Capabilities = capabilities
			if _, err := service.SetModelDefaults(t.Context(), keyed(&webv1.SetModelDefaultsRequest{Scope: scope, BaseRevision: view.Local.GetRevision(), PreviewSources: view.Sources, TeamModel: p})); err != nil {
				t.Fatal(label, err)
			}
			profiles[label] = p
		}
	}
	return profiles
}

func ocProject(t *testing.T, f *filesFixture, repo, goal string, p *webv1.TeamModelProfile, level webv1.PermissionLevel) string {
	t.Helper()
	reply, err := f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{RunnerId: f.m.id, RepositoryId: repo, Goal: goal, Harness: "opencode", ModelId: &p.ModelId, PermissionLevel: level.Enum()}))
	if err != nil {
		t.Fatal(err)
	}
	return reply.Msg.GetLeadAgentId()
}

type ocAsked struct{ agent, action string }

// ocAllowAll answers every open request with allow, and records it.
func ocAllowAll(t *testing.T, f *filesFixture) func() []ocAsked {
	client := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	var mu sync.Mutex
	var asked []ocAsked
	// Keep the watch open for the whole test, including runs longer than
	// the request client's timeout. Answers still have their own deadline.
	streams := copyProjectHTTPClient(f.server.HTTPClient)
	streams.Timeout = 0
	watch, err := lgtmv1connect.NewRequestServiceClient(streams, f.server.URL).WatchRequests(t.Context(), connect.NewRequest(&webv1.WatchRequestsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		defer watch.Close()
		known := map[string]bool{}
		for watch.Receive() {
			requests := watch.Msg().GetAll().GetRequests()
			if saved := watch.Msg().GetSaved(); saved != nil {
				requests = []*webv1.Request{saved}
			}
			for _, q := range requests {
				if q.State != webv1.RequestState_REQUEST_STATE_OPEN || known[q.Id] {
					continue
				}
				known[q.Id] = true
				mu.Lock()
				asked = append(asked, ocAsked{q.AgentId, q.GetPermission().GetAction().String()})
				mu.Unlock()
				if _, err := stageOneAnswer(t, client, &webv1.AnswerRequestRequest{RequestId: q.Id, Answer: &webv1.AnswerRequestRequest_Decision{Decision: webv1.RequestDecision_REQUEST_DECISION_ALLOW}}); err != nil {
					t.Errorf("answering permission: %v", err)
				}
			}
		}
		if t.Context().Err() == nil {
			t.Errorf("The permission watch ended early: %v", watch.Err())
		}
	}()
	t.Cleanup(func() { <-ended })
	return func() []ocAsked { mu.Lock(); defer mu.Unlock(); return append([]ocAsked(nil), asked...) }
}

func ocOrder(t *testing.T, f *filesFixture, key *webv1.ModelWorkKey, profiles ...*webv1.TeamModelProfile) {
	t.Helper()
	service := lgtmv1connect.NewSettingsServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	view := ocView(t, f)
	ladder := &webv1.ModelLadder{}
	for _, p := range profiles {
		choice := &webv1.ModelSelection{Harness: p.Harness, ModelId: p.ModelId, CanonicalModel: p.CanonicalModel, Vendor: p.Vendor,
			EffortId: "fixed", Effort: webv1.ModelEffort_MODEL_EFFORT_FIXED, LaunchTier: webv1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}
		ladder.Rungs = append(ladder.Rungs, &webv1.ModelLadderRung{RungId: p.Label, Selection: choice, Origin: webv1.ModelOrigin_MODEL_ORIGIN_USER_EDIT})
	}
	if _, err := service.SetModelDefaults(t.Context(), keyed(&webv1.SetModelDefaultsRequest{Scope: &webv1.ModelDefaultsScope{Target: &webv1.ModelDefaultsScope_ServiceId{ServiceId: "service"}},
		BaseRevision: view.GetLocal().GetRevision(), PreviewSources: view.GetSources(), Edits: []*webv1.ModelDefaultsEdit{{Change: &webv1.ModelDefaultsEdit_WorkOverride{WorkOverride: &webv1.ModelWorkOverride{Key: key, Ladder: ladder}}}}})); err != nil {
		t.Fatal(err)
	}
}

// Server selection only: Claude Code is the scripted stand-in and OpenCode never starts here.
// A builder that was assigned to the local model is resumed after the owner's order changed.
func TestOpenCodeResumeAfterReorder(t *testing.T) {
	f := newFilesFixture(t, false)
	// The stand-in cannot describe OpenCode, so the description that the real runner reports is stored directly.
	id := newPairedID()
	choice, err := proto.Marshal(&webv1.HarnessChoice{Id: id, RunnerId: f.m.id, Harness: "opencode", Result: &webv1.HarnessChoice_Description{Description: &webv1.HarnessDescription{
		AdapterVersion: "1.19.6", SignedIn: true, Models: []*webv1.HarnessModel{{Id: "local-0011223344556677/qwen", Label: "qwen", ModelProvider: proto.String("local")}},
		Modes:  []*webv1.HarnessOption{{Id: "plan", Label: "Plan"}, {Id: "build", Label: "Build"}},
		Levels: []webv1.PermissionLevel{1, 2, 3, 4, 5}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec(t.Context(), "INSERT INTO harness_choices(id,machine_id,harness,present,describe_command_id,result) VALUES($1,$2,'opencode',true,$1,$3)", id, f.m.id, choice); err != nil {
		t.Fatal(err)
	}
	qwen := ocApprove(t, f)["qwen"]
	key := &webv1.ModelWorkKey{WorkKind: webv1.ModelWorkKind_MODEL_WORK_KIND_BUILDER, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: webv1.ModelComplexity_MODEL_COMPLEXITY_MEDIUM}
	ocOrder(t, f, key, qwen)
	f.m.setPlan(func(_ string, start *linkv1.StartAgent) [][]sprintSevenAction {
		if openingGoal(start) == "Start a local builder" {
			return [][]sprintSevenAction{{sevenCall(sprintSevenCall{Tool: "start_worker", Result: "w", Arguments: modelPolicyWorkerArguments("builder", "Build the settings panel")}), sevenText("Started.")}}
		}
		return nil
	})
	_, lead := f.m.createProject(t, settingsRepository(t, f.m), "Start a local builder", "claude")
	worker := f.workerWithTask(t, lead, "Build the settings panel")
	_, start := f.m.latestStart(t, worker, 0)
	if start.Harness != "opencode" || start.GetModelId() != qwen.ModelId {
		t.Fatal("expected a local start")
	}
	f.log.wait(t, 30*time.Second, "the refused start", worker, func(a *webv1.Agent) bool { return a.GetFailure() != nil })
	// The owner puts Claude first for new builders.
	saveSettingsModel(t, f.server, nil, &webv1.ModelWorkKey{WorkKind: webv1.ModelWorkKind_MODEL_WORK_KIND_BUILDER, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: webv1.ModelComplexity_MODEL_COMPLEXITY_MEDIUM}, settingsSonnet, "high")
	before := f.m.startCount()
	_, err = f.agents.ResumeAgent(t.Context(), keyed(&webv1.ResumeAgentRequest{AgentId: worker}))
	if err != nil {
		t.Fatal(err)
	}
	_, start = f.m.latestStart(t, worker, before)
	if start.Harness != "claude" || start.GetModelId() != settingsSonnet || start.GetEffortId() != "high" || start.GetResumeSessionId() != "" {
		t.Fatal("the failed builder did not restart with the current choice for builders")
	}
}

func TestOpenCodeInventoryResumeAndAttachment(t *testing.T) {
	t.Parallel()
	m := newOCModel()
	defer m.server.Close()
	f, profiles := ocReview(t, m)
	ocAllowAll(t, f)
	repo, _ := f.m.addRepository(t, nil)
	agent := ocProject(t, f, repo, "LOADING", profiles["qwen"], 5)
	f.idle(t, agent, "the initial goal")
	// The owner loads another model into the server and scans again. The approved one is unchanged.
	f.stop(t, agent)
	m.mu.Lock()
	m.models = []string{"other", "qwen", "newcomer"}
	m.mu.Unlock()
	if _, err := f.page.ScanRunnerHarnesses(t.Context(), keyed(&webv1.ScanRunnerHarnessesRequest{Id: f.m.id})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the new inventory", func() bool {
		for _, p := range ocView(t, f).TeamModels {
			if p.Label == "newcomer" {
				return true
			}
		}
		return false
	})
	before := f.m.startCount()
	f.resume(t, agent)
	_, start := f.m.latestStart(t, agent, before)
	if start.GetResumeSessionId() == "" {
		t.Error("no saved session")
	}
	f.idle(t, agent, "resume")
	f.send(t, agent, "DOYOUKNOW")
	waitFor(t, 20*time.Second, "the answer", func() bool { return m.last("DOYOUKNOW").model != "" })
	if !strings.Contains(m.last("DOYOUKNOW").messages, "LOADING") {
		t.Error("lost earlier history")
	}
	files := &stageTwoAttachmentFixture{sprintSevenFixture: nil, files: lgtmv1connect.NewAttachmentServiceClient(f.server.HTTPClient, f.server.URL)}
	attachment := files.upload(t, agent, stageTwoAttachmentFile{name: "notes.txt", declared: "text/plain", data: []byte("the attached secret is 99")})
	if _, err := f.agents.SendMessage(t.Context(), keyed(&webv1.SendMessageRequest{AgentId: agent, Text: "ATTACHED look", AttachmentIds: []string{attachment.Id}})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "the attachment message", func() bool { return m.last("ATTACHED").model != "" })
	user := m.last("ATTACHED").user
	if at := strings.Index(user, "/run/"); at >= 0 {
		path := user[at:]
		path = path[:strings.Index(path, ".txt")+4]
		read, _ := json.Marshal(map[string]string{"filePath": path})
		m.mu.Lock()
		m.scripts["openit"] = []ocCall{{"read", string(read)}}
		m.mu.Unlock()
		f.send(t, agent, "scn-openit;")
		waitFor(t, 20*time.Second, "the read", func() bool { return len(m.last("scn-openit;").results) > 0 })
		if !strings.Contains(m.last("scn-openit;").results[0], "99") {
			t.Error("could not read attached notes")
		}
	} else {
		t.Error("missing attachment path")
	}
}

func TestOpenCodePermissionsAndSearch(t *testing.T) {
	t.Parallel()
	m := newOCModel()
	defer m.server.Close()
	f, profiles := ocReview(t, m)
	asked := ocAllowAll(t, f)
	m.scripts["tools"] = []ocCall{{"read", `{"filePath":"notes.md"}`}, {"glob", `{"pattern":"*.md"}`}, {"grep", `{"pattern":"ocneedle"}`}, {"write", `{"filePath":"answer.txt","content":"written"}`}, {"bash", `{"command":"echo executed","description":"test command"}`}}
	m.scripts["outside"] = append(slices.Clone(m.scripts["tools"][:4]), ocCall{"bash", `{"command":"cd /usr/lib && echo executed","description":"enter system folder"}`})
	repo, _ := f.m.addRepository(t, func(dir string) {
		if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("ocneedle"), 0644); err != nil {
			t.Fatal(err)
		}
	})
	for level := 1; level <= 5; level++ {
		goal := fmt.Sprintf("level%d scn-tools;", level)
		if level == 1 || level == 5 {
			goal = fmt.Sprintf("level%d scn-outside;", level)
		}
		agent := ocProject(t, f, repo, goal, profiles["qwen"], webv1.PermissionLevel(level))
		f.idle(t, agent, "the tool sequence")
		var requests []string
		for _, q := range asked() {
			if q.agent == agent {
				requests = append(requests, q.action)
			}
		}
		results := m.last(goal).results
		wantRequests := []string{"", "", "REQUEST_ACTION_EDIT REQUEST_ACTION_EXECUTE", "REQUEST_ACTION_EXECUTE", "REQUEST_ACTION_EXECUTE", ""}[level]
		if strings.Join(requests, " ") != wantRequests {
			t.Errorf("level %d asks %v", level, requests)
		}
		if len(results) != 5 {
			t.Errorf("level %d stopped after %d results", level, len(results))
		} else {
			for j, want := range []string{"ocneedle", "notes.md", "ocneedle", "wrote", "executed"} {
				if level == 1 && j >= 3 {
					want = "read-only"
				}
				if !strings.Contains(strings.ToLower(results[j]), want) {
					t.Errorf("level %d, tool %d got %.170s", level, j, results[j])
				}
			}
		}
		f.stop(t, agent)
	}
}

func TestOpenCodeOverflow(t *testing.T) {
	t.Parallel()
	m := newOCModel()
	defer m.server.Close()
	var overflow atomic.Bool
	m.hook = func(w http.ResponseWriter, r *http.Request, s ocSeen) bool {
		if strings.Contains(s.user, "REMEMBER") && len(s.tools) > 0 {
			m.text(w, s.model, "Ready.", 1200)
			return true
		}
		if strings.Contains(s.user, "OVERFLOW") && len(s.tools) > 0 && !overflow.Swap(true) {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"code":400,"message":"the request exceeds the available context size. try increasing the context size or enable context shift","type":"exceed_context_size_error"}}`)
			return true
		}
		return false
	}
	f, profiles := ocReview(t, m)
	repo, _ := f.m.addRepository(t, nil)
	agent := ocProject(t, f, repo, "REMEMBER", profiles["qwen"], 5)
	f.idle(t, agent, "the first goal")
	if got := f.log.latest(agent).GetContext().GetWindowTokens(); got != 64000 {
		t.Errorf("reported context size %d", got)
	}
	f.send(t, agent, "OVERFLOW")
	waitFor(t, 25*time.Second, "a summary and continuation", func() bool {
		failed, summary := false, false
		for _, s := range m.snapshot() {
			if failed && len(s.tools) == 0 {
				summary = true
			}
			if strings.Contains(s.user, "OVERFLOW") && len(s.tools) > 0 {
				if summary {
					return true
				}
				failed = true
			}
		}
		return false
	})
}
func (m *ocModel) text(w http.ResponseWriter, model, text string, prompt int) {
	w.Header().Set("Content-Type", "text/event-stream")
	b, _ := json.Marshal(map[string]any{"id": "r", "object": "chat.completion.chunk", "created": 1, "model": model, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "content": text}, "finish_reason": nil}}})
	fmt.Fprintf(w, "data: %s\n\n", b)
	b, _ = json.Marshal(map[string]any{"id": "r", "object": "chat.completion.chunk", "created": 1, "model": model, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
		"usage": map[string]int{"prompt_tokens": prompt, "completion_tokens": 10, "total_tokens": prompt + 10}})
	fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
}

func TestOpenCodeFailedConfiguration(t *testing.T) {
	if os.Getenv("LGTM_TEST_OPENCODE_ARCHIVE") == "" {
		t.Skip("Pinned package unavailable")
	}
	api := httptest.NewServer(http.NotFoundHandler())
	defer api.Close()
	f, _, _ := settingsInstallMachine(t, "opencode")
	page := harnessSettingsPage(f)
	receipt, err := page.InstallHarness(t.Context(), keyed(&webv1.InstallHarnessRequest{RunnerId: f.m.id, Harness: "opencode", LocalModelUrl: api.URL + "/wrong"}))
	if err != nil {
		t.Fatal(err)
	}
	progress := installEnd(t, f, receipt.Msg.InstallId)
	if progress.State != webv1.HarnessInstallState_HARNESS_INSTALL_STATE_FAILED || !strings.Contains(string(progress.Output), "unavailable") {
		t.Errorf("wrong configuration state %v or missing reason", progress.State)
	}
	raw := scalar[[]byte](t, f.db, `SELECT result FROM harness_choices WHERE machine_id=$1 AND harness='opencode'`, f.m.id)
	var choice webv1.HarnessChoice
	if proto.Unmarshal(raw, &choice) != nil || choice.GetDescription().GetLocalModelFailure() != webv1.LocalModelFailure_LOCAL_MODEL_FAILURE_MODELS_PATH {
		t.Error("missing card reason for invalid server path")
	}
}
