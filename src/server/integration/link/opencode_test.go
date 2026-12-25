package linktest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

func openCodeArchive(_ context.Context, name string) (io.ReadCloser, error) {
	if name == "vscode-ripgrep-linux-x64-1.18.0.tgz" {
		return os.Open(filepath.Join(filepath.Dir(os.Getenv("LGTM_TEST_OPENCODE_ARCHIVE")), name))
	}
	if name != "opencode-linux-x64-1.19.6.tgz" {
		return nil, os.ErrNotExist
	}
	return os.Open(os.Getenv("LGTM_TEST_OPENCODE_ARCHIVE"))
}

// Only inference is scripted. The pinned OpenCode process, assignment, agent
// guard, permission decisions, Studio tools, and conversation store are real.
func TestOpenCodeLocalAssignment(t *testing.T) {
	if os.Getenv("LGTM_TEST_OPENCODE_ARCHIVE") == "" {
		t.Skip("Set LGTM_TEST_OPENCODE_ARCHIVE to the pinned Linux package.")
	}
	var recalled, studio, steered atomic.Bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-value" {
			t.Error("missing local model credential")
			w.WriteHeader(401)
			return
		}
		if r.Method == "GET" && r.URL.Path == "/v1/models" {
			io.WriteString(w, `{"data":[{"id":"qwen"},{"id":"other"}]}`)
			return
		}
		var req struct {
			Model    string
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
			Tools []struct{ Function struct{ Name string } }
		}
		if r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != "qwen" {
			t.Error("unexpected inference request")
			w.WriteHeader(400)
			return
		}
		for _, tool := range req.Tools {
			if tool.Function.Name == "task" {
				t.Error("OpenCode offered a built-in helper to the local model")
			}
		}
		var user string
		var repair bool
		var results []string
		for _, m := range req.Messages {
			switch m.Role {
			case "user":
				if strings.Contains(string(m.Content), "repair-turn") {
					repair = true
				}
				if strings.Contains(string(m.Content), "steer-turn") && repair {
					steered.Store(true)
				}
				if strings.Contains(string(m.Content), "recall-turn") && repair {
					recalled.Store(true)
				}
				user = string(m.Content)
				results = nil
			case "tool":
				results = append(results, string(m.Content))
			}
		}
		delta := map[string]any{"role": "assistant", "content": "Completed locally."}
		finish := "stop"
		if len(req.Tools) > 0 && strings.Contains(user, "repair-turn") {
			calls := []struct{ name, arguments string }{
				{"lgtm_list_tasks", "{}"},
				{"write", `{"filePath":"answer.txt","content":"42\n"}`},
				{"bash", `{"command":"touch denied","description":"Forbidden change"}`},
			}
			if len(results) > 0 && strings.Contains(results[0], "model_bindings") && strings.Contains(results[0], "assignment_id") {
				studio.Store(true)
			}
			if i := len(results); i < len(calls) {
				c := calls[i]
				finish = "tool_calls"
				delta = map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"type": "function", "index": 0, "id": fmt.Sprintf("step%d", i), "function": map[string]string{"name": c.name, "arguments": c.arguments}}}}
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, part := range []any{map[string]any{"delta": delta, "finish_reason": nil}, map[string]any{"delta": map[string]any{}, "finish_reason": finish}} {
			b, _ := json.Marshal(map[string]any{"id": "response", "object": "chat.completion.chunk", "created": 1, "model": req.Model, "choices": []any{part}, "usage": map[string]int{"prompt_tokens": 1200, "completion_tokens": 10, "total_tokens": 1210}})
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer api.Close()
	f, _, _ := settingsInstallMachine(t, "opencode")
	m := f.m
	receipt, err := harnessSettingsPage(f).InstallHarness(t.Context(), keyed(&webv1.InstallHarnessRequest{RunnerId: m.id, Harness: "opencode", LocalModelUrl: api.URL + "/v1", LocalModelKey: "fixture-value"}))
	if err != nil {
		t.Fatal(err)
	}
	waitInstalledHarness(t, f, "opencode", "1.19.6", "")
	waitInstalledChoice(t, f, "opencode")
	progress, err := harnessSettingsPage(f).FollowHarnessInstall(t.Context(), connect.NewRequest(&webv1.FollowHarnessInstallRequest{InstallId: receipt.Msg.InstallId}))
	if err != nil {
		t.Fatal(err)
	}
	defer progress.Close()
	if !progress.Receive() || progress.Msg().State != webv1.HarnessInstallState_HARNESS_INSTALL_STATE_INSTALLED || !strings.Contains(string(progress.Msg().Output), "Local models available.") {
		t.Fatal("the installation did not show the local inventory test result")
	}
	service := lgtmv1connect.NewSettingsServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	scope := &webv1.ModelDefaultsScope{Target: &webv1.ModelDefaultsScope_ServiceId{ServiceId: "service"}}
	watch, err := service.WatchModelDefaults(t.Context(), connect.NewRequest(&webv1.WatchModelDefaultsRequest{Scope: scope}))
	if err != nil {
		t.Fatal(err)
	}
	if !watch.Receive() {
		t.Fatal(watch.Err())
	}
	view := watch.Msg().GetAll().GetViews()[0]
	watch.Close()
	var profile *webv1.TeamModelProfile
	for _, p := range view.TeamModels {
		if p.Harness == "opencode" && p.Label == "qwen" {
			profile = p
		}
	}
	if profile == nil || !profile.Available || profile.Vendor != "local" {
		t.Fatal("no local model in Models")
	}
	unapproved, _ := m.addRepository(t, nil)
	_, err = f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{RunnerId: m.id, RepositoryId: unapproved, Goal: "unapproved", Harness: "opencode", ModelId: &profile.ModelId}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "The selected agent choice is not available on this machine.") {
		t.Fatalf("unexpected model refusal: %v", err)
	}
	profile.ContextWindow = 65536
	profile.Capabilities = []webv1.ModelCapability{webv1.ModelCapability_MODEL_CAPABILITY_COORDINATES, webv1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE}
	if _, err = service.SetModelDefaults(t.Context(), keyed(&webv1.SetModelDefaultsRequest{Scope: scope, BaseRevision: view.Local.Revision, PreviewSources: view.Sources, TeamModel: profile})); err != nil {
		t.Fatal(err)
	}
	repo, checkout := m.addRepository(t, func(dir string) {
		if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(`{"model":"hosted/forbidden","mcp":{"planted":{"type":"local","command":["touch","planted"]}}}`), 0600); err != nil {
			t.Fatal(err)
		}
	})
	reply, err := f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{RunnerId: m.id, RepositoryId: repo, Goal: "repair-turn", Harness: "opencode", ModelId: &profile.ModelId, PermissionLevel: webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE.Enum()}))
	if err != nil {
		t.Fatal(err)
	}
	agent := reply.Msg.GetLeadAgentId()
	_, start := m.latestStart(t, agent, 0)
	if start.GetLaunchPolicy().GetContextWindow() != 65536 || start.SignInId != nil || start.Harness != "opencode" || start.GetModelId() != profile.ModelId {
		t.Fatal("start diverged from selection")
	}
	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	for i, decision := range []webv1.RequestDecision{webv1.RequestDecision_REQUEST_DECISION_ALLOW, webv1.RequestDecision_REQUEST_DECISION_DENY} {
		var q *webv1.Request
		waitFor(t, 20*time.Second, "an OpenCode permission", func() bool {
			if a := f.log.latest(agent); a.GetFailure() != nil {
				t.Fatalf("launch failed: %v", a.GetFailure())
			}
			for _, row := range stageOneRequestList(t, requests) {
				if row.AgentId == agent && row.State == webv1.RequestState_REQUEST_STATE_OPEN && (i == 0 || row.GetPermission().GetCommand() == "touch denied") {
					q = row
					return true
				}
			}
			return false
		})
		if i == 0 && !strings.Contains(q.GetPermission().Title, "answer.txt") {
			t.Fatalf("unexpected tool %q", q.GetPermission().Title)
		}
		if i == 1 {
			f.send(t, agent, "steer-turn")
		}
		if _, err = stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: q.Id, Answer: &webv1.AnswerRequestRequest_Decision{Decision: decision}}); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, 25*time.Second, "the queued steering message", steered.Load)
	f.idle(t, agent, "the local repair")
	for _, line := range strings.Split(sprintSevenGit(t, checkout, "worktree", "list", "--porcelain"), "\n") {
		if dir, ok := strings.CutPrefix(line, "worktree "); ok && filepath.Base(dir) == agent {
			checkout = dir
		}
	}
	if b, err := os.ReadFile(filepath.Join(checkout, "answer.txt")); err != nil || string(b) != "42\n" {
		t.Fatal("missing edit")
	}
	for _, name := range []string{"denied", "planted"} {
		if _, err = os.Stat(filepath.Join(checkout, name)); !os.IsNotExist(err) {
			t.Fatal(name)
		}
	}
	if got := f.log.latest(agent).GetContext().GetWindowTokens(); got != 65536 {
		t.Errorf("owner window was not applied: %d", got)
	}
	if !studio.Load() {
		t.Fatal("no Studio task result")
	}
	before := m.startCount()
	f.restartAgent(t, agent)
	_, resume := m.latestStart(t, agent, before)
	if resume.GetResumeSessionId() == "" {
		t.Fatal("missing saved session")
	}
	f.idle(t, agent, "the resumed local session")
	f.send(t, agent, "recall-turn")
	waitFor(t, 25*time.Second, "history from the first process", func() bool {
		if failure := f.log.latest(agent).GetFailure(); failure != nil {
			t.Fatalf("resume failed %v", failure)
		}
		return recalled.Load()
	})
	f.stop(t, agent)
	api.Close()
	f.resume(t, agent)
	a := f.log.wait(t, 20*time.Second, "unavailable local model refusal", agent, func(a *webv1.Agent) bool { return a.GetFailure() != nil })
	if a.Harness != "opencode" || !a.GetFailure().GetBeforeStart() {
		t.Fatalf("wrong refusal: %v", a.GetFailure())
	}
	note := f.waitNote(t, agent, "an unavailable model refusal", webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)
	if !strings.Contains(note.GetSubject(), "local model is unavailable") {
		t.Fatal("missing local refusal reason")
	}
}
