package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
)

const siteScreens = 66

// importSite plays the application with its 66 pages: its sources, its running preview in a browser
// and the drawing in the checkout of the import.
type importSite struct {
	mu               sync.Mutex
	picture, drawing []byte
	// lost picks calls that the machine carries out without a usable answer.
	lost func(*linkv1.MachineCall) bool
	// meet holds back each capture until the test lets it go on.
	meet func()
}

// lose lets the machine lose its answers to these calls until the next change.
func (s *importSite) lose(lost func(*linkv1.MachineCall) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lost = lost
}

// saved returns the drawing as the checkout holds it.
func (s *importSite) saved() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.drawing
}

func sitePicture(t *testing.T) []byte {
	t.Helper()
	var picture bytes.Buffer
	sqliteCheck(t, png.Encode(&picture, image.NewGray(image.Rect(0, 0, 2, 2))))
	return picture.Bytes()
}

func siteRoute(n int) string { return fmt.Sprintf("/page-%02d", n) }

// answers tells whether the site answers a call of the server.
func (s *importSite) answers(call *linkv1.MachineCall) bool {
	return s != nil && (call.GetArchitecture().GetProbe().GetImportSince() != "" || call.GetHttpExchange() != nil || call.GetResolveObjects() != nil ||
		call.GetStatFile().GetPath() == "design/import-interface.fig" || call.GetReadFile().GetPath() == "design/import-interface.fig" || call.GetWriteFile() != nil ||
		call.GetReadFile().GetPath() == "web/routes.ts")
}

// answer returns the bytes that follow the reply.
func (s *importSite) answer(call *linkv1.MachineCall, upload []byte, reply *linkv1.CallReply) []byte {
	if s.meet != nil && call.GetHttpExchange().GetCapture() != nil {
		s.meet()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lost != nil && s.lost(call) {
		defer func() {
			reply.Result = &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: "The answer was lost."}}
		}()
	}
	info := func(data []byte) *linkv1.FileInfo {
		sum := sha256.Sum256(data)
		return &linkv1.FileInfo{Size: uint64(len(data)), Sha256: sum[:]}
	}
	switch kind := call.GetKind().(type) {
	case *linkv1.MachineCall_Architecture:
		probe := &linkv1.ArchitectureProbeReply{Revision: strings.Repeat("b", 40), Compared: true, ImportCompared: true}
		reply.Result = &linkv1.CallReply_Architecture{Architecture: &linkv1.ArchitectureCallReply{Result: &linkv1.ArchitectureCallReply_Probe{Probe: probe}}}
	case *linkv1.MachineCall_ResolveObjects:
		objects := make([]string, len(kind.ResolveObjects.Paths))
		for at := range objects {
			objects[at] = strings.Repeat("e", 40)
		}
		reply.Result = &linkv1.CallReply_ResolveObjects{ResolveObjects: &linkv1.ResolvedObjects{Objects: objects}}
	case *linkv1.MachineCall_WriteFile:
		base := info(s.drawing)
		if s.drawing != nil && !bytes.Equal(kind.WriteFile.BaseSha256, base.Sha256) {
			reply.Result = &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, Detail: "The drawing changed."}}
			return nil
		}
		s.drawing = upload
		reply.Result = &linkv1.CallReply_WriteFile{WriteFile: &linkv1.WriteFileReply{Sha256: info(upload).Sha256}}
	case *linkv1.MachineCall_StatFile, *linkv1.MachineCall_ReadFile:
		data := s.drawing
		if call.GetReadFile().GetPath() == "web/routes.ts" {
			var routes []string
			for n := range siteScreens {
				routes = append(routes, "'"+siteRoute(n)+"'")
			}
			data = []byte("export function Button() {}\nexport function Header() {}\nexport const routes = [" + strings.Join(routes, ", ") + "]")
		}
		if data == nil {
			reply.Result = &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, Detail: "The checkout has no drawing."}}
			return nil
		}
		if call.GetStatFile() != nil {
			reply.Result = &linkv1.CallReply_StatFile{StatFile: info(data)}
			return nil
		}
		reply.Result = &linkv1.CallReply_ReadFile{ReadFile: info(data)}
		return data
	case *linkv1.MachineCall_HttpExchange:
		reply.Result = &linkv1.CallReply_HttpExchange{HttpExchange: &linkv1.HttpResponseHead{Status: 200}}
		if kind.HttpExchange.CompareUi {
			return []byte("[]")
		}
		page := kind.HttpExchange.Capture
		data, _ := json.Marshal(map[string]any{"script": page, "state": []string{"enabled"}, "landed": page.GetRoute(), "spec": map[string]any{"t": "frame"}, "browser": s.picture})
		return data
	}
	return nil
}

// drawingTools plays the design editor. Each captured page becomes one more node of the drawing.
func drawingTools(picture []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		var call struct {
			Operation string
			Arguments struct {
				Action, Kind string
				Jobs         []struct {
					Capture struct{ Script *linkv1.UiPageScript }
				}
				Capture struct{ Script *linkv1.UiPageScript }
			}
		}
		if err := json.Unmarshal([]byte(req.FormValue("request")), &call); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		form := multipart.NewWriter(w)
		w.Header().Set("Content-Type", form.FormDataContentType())
		result := func(value any) {
			data, _ := json.Marshal(value)
			_ = form.WriteField("result", string(data))
		}
		switch {
		case call.Operation != "ui_import":
			result([]string{})
		case len(call.Arguments.Jobs) > 0:
			var drawing bytes.Buffer
			if document, _, err := req.FormFile("document"); err == nil {
				_, _ = drawing.ReadFrom(document)
			}
			var drawings, checks []any
			for _, job := range call.Arguments.Jobs {
				route := job.Capture.Script.GetRoute()
				fmt.Fprintln(&drawing, route)
				drawings = append(drawings, map[string]any{"node": "1:" + strings.TrimPrefix(route, "/page-"), "snapshot": "saved"})
				checks = append(checks, map[string]any{"placement": true, "interaction": true, "renders": [][]byte{picture}})
			}
			result(map[string]any{"drawings": drawings, "checks": checks})
			if call.Arguments.Action != "check" {
				_ = form.WriteField("document", drawing.String())
			}
		case call.Arguments.Action == "check":
			renders := [][]byte{picture}
			if call.Arguments.Kind == "component" {
				renders = append(renders, picture)
			}
			result(map[string]any{"placement": true, "interaction": true, "renders": renders})
		default:
			var drawing bytes.Buffer
			if document, _, err := req.FormFile("document"); err == nil {
				_, _ = drawing.ReadFrom(document)
			}
			route := call.Arguments.Capture.Script.GetRoute()
			fmt.Fprintln(&drawing, route)
			result(map[string]any{"node": "1:" + strings.TrimPrefix(route, "/page-"), "snapshot": "saved", "instances": []any{}})
			_ = form.WriteField("document", drawing.String())
		}
		_ = form.Close()
	}
}

// worker starts an agent of the import and reports it as running.
func (i *wholeImport) worker(request *linkv1.StartWorkerRequest, worktree *string) *linkv1.Command {
	i.t.Helper()
	start := i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartWorker{StartWorker: request}}).GetStartWorker()
	if start.GetQueuedStartId() != "" {
		i.t.Fatalf("The worker is still queued: %s.", start.GetQueuedReason())
	}
	id := start.GetWorkerId()
	if id == "" {
		i.t.Fatalf("Missing worker id: %v", start)
	}
	command := i.next(func(c *linkv1.Command) bool { return c.GetStartAgent().GetAgentId() == id })
	i.started(command, worktree)
	return command
}

// preview starts the application in the checkout of the lead.
func (i *wholeImport) preview() string {
	i.t.Helper()
	launch := func(component string) *linkv1.CallToolResponse {
		return i.tool(i.lead, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartImportPreview{StartImportPreview: &linkv1.StartImportPreviewRequest{
			Name: "site", Component: component, Command: "go run ./web", Port: 4310}}})
	}
	if refusal := launch("api").GetRefusal(); !strings.Contains(refusal.GetSentence(), `["web"]`) {
		i.t.Fatalf("The permission for web started api: %v", refusal)
	}
	started := launch("web")
	id := started.GetStartImportPreview().GetPreviewId()
	if started.GetStartImportPreview().GetState() != "starting" {
		i.t.Fatalf("The preview did not start: %v", started)
	}
	command := i.next(func(c *linkv1.Command) bool { return c.GetRunPreview() != nil })
	if run := command.GetRunPreview(); run.PreviewId != id || run.CheckoutPath != "/work/import" || run.SourceCommit != i.head || run.ComponentPath != "web" || len(run.PackageManifests) != 1 || run.PackageManifests[0] != "web/ui/package.json" || !run.PreparePackages || len(run.WorkspaceLockfiles) != 1 || run.WorkspaceLockfiles[0] != "pnpm-lock.yaml" {
		i.t.Fatalf("The runner got the preview %v.", run)
	}
	i.event(&linkv1.Event{Report: &linkv1.Event_PreviewObserved{PreviewObserved: &linkv1.PreviewObserved{PreviewId: id, State: linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING}}})
	i.done(command)
	return id
}

// review starts the independent reviewer with the permission of the owner, because one vendor is signed
// in. It opens each screen, its state after a slash or the demo of a component, in the isolated browser and accepts every check.
func (i *wholeImport) review(sprint, team string, screens []string) {
	i.t.Helper()
	question := i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_AskOwner{AskOwner: &linkv1.AskOwnerRequest{Question: "May the author's vendor review the interface?",
		SameVendorReview: true, ReviewedSubjectId: team, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM}}}).GetAskOwner().GetRequestId()
	// The browser becomes unavailable after the question. The owner can
	// still grant this review, and the same grant works after recovery.
	i.write(`INSERT INTO import_browser_waits(sprint_id,submission,attempts,waiting)
 SELECT sprint_id,max(number),1,1 FROM sprint_outputs WHERE sprint_id=$1 AND phase_id='collect' GROUP BY sprint_id
 ON CONFLICT (sprint_id) DO UPDATE SET submission=excluded.submission,waiting=1`, sprint)
	_, err := i.requests.AnswerRequest(i.t.Context(), projectRequest(&webv1.AnswerRequestRequest{RequestId: question, Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}}, i.key()))
	sqliteCheck(i.t, err)
	var grant, goal string
	i.read("SELECT coalesce(max(id),'') FROM model_policy_grants WHERE consumed_resolution_id IS NULL", nil, &grant)
	if grant == "" {
		i.t.Fatal("a browser wait discarded the owner's approval")
	}
	i.write("UPDATE import_browser_waits SET waiting=0 WHERE sprint_id=$1", sprint)
	i.read("SELECT goal FROM sprints WHERE id=$1", []any{sprint}, &goal)
	// The answer starts the next turn of an idle lead, and a tool works only during a turn.
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var working bool
		i.read("SELECT state='working' AND active_turn IS NOT NULL FROM agents WHERE id=$1", []any{i.lead.GetStartAgent().AgentId}, &working)
		if working {
			break
		}
		if time.Now().After(deadline) {
			i.t.Fatal("The answer of the owner started no turn of the lead.")
		}
	}
	request := &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_REVIEWER, ReviewedSubjectId: team, UserModelGrantId: &grant,
		WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, ComplexityReason: "It has one drawing.", Task: strings.Repeat("x", 32768)}
	// A refusal must leave the same grant available for the shorter advice.
	refusal := i.tool(i.lead, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartWorker{StartWorker: request}}).GetRefusal()
	if refusal.GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST || !strings.Contains(refusal.GetSentence(), "bytes") {
		i.t.Fatalf("Expected an advice limit in bytes, got %v.", refusal)
	}
	request.Task = "Judge the submitted pictures."
	start := i.worker(request, nil)
	message := start.GetStartAgent().GetGoal()
	progress, err := i.work.GetImportProgress(i.t.Context(), projectRequest(&webv1.GetImportProgressRequest{ProjectId: i.project}, i.key()))
	sqliteCheck(i.t, err)
	n := slices.IndexFunc(progress.Msg.Reviews, func(r *webv1.ImportReviewProgress) bool { return r.SprintId == sprint })
	if n < 0 {
		i.t.Fatal("missing review", sprint)
	}
	r := progress.Msg.Reviews[n]
	var label, sprintID string
	var statement uint32
	i.read("SELECT a.assignment_label,q.sprint_id,q.statement FROM agents a JOIN requests q ON q.id=$1 WHERE a.id=$2", []any{question, start.GetStartAgent().AgentId}, &label, &sprintID, &statement)
	if label != fmt.Sprintf("%d. %s", r.Number, r.Title) || sprintID != sprint || statement != r.Number || r.ReviewerId != start.GetStartAgent().AgentId || r.TeamId != team || r.State != "running" || progress.Msg.Delivery != "queued" {
		i.t.Fatal(label, sprintID, statement, r, progress.Msg.Delivery)
	}
	if !strings.Contains(message, "Required checks, assigned by Studio:") || strings.Count(message, request.Task) != 1 {
		i.t.Fatal("The reviewer must receive Studio's checks and the lead's advice once.")
	}
	if !strings.Contains(message, "kind preview_review") {
		i.t.Fatal("missing preview sweep instructions")
	}
	for _, bad := range []*linkv1.ReadDesignRecordRequest{
		{Kind: "preview_review", PreviewId: new("live")},
		{Kind: "preview_review", Cursor: new("other-assignment/4")},
		{Kind: "preview_review", ScreenId: new("another-team")},
	} {
		if i.tool(start, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ReadDesignRecord{ReadDesignRecord: bad}}).GetRefusal() == nil {
			i.t.Fatal("accepted unassigned review options", bad)
		}
	}
	sweep := &linkv1.ReadDesignRecordRequest{Kind: "preview_review"}
	var visited []string
	for {
		reply := i.tool(start, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ReadDesignRecord{ReadDesignRecord: sweep}})
		record := reply.GetReadDesignRecord()
		if record == nil || record.Revision == 0 || len(record.ScreenshotJpeg) == 0 {
			i.t.Fatalf("missing submitted pictures: %s", reply)
		}
		var results struct {
			Commit string
			Pages  []struct{ Target, State, Observation string }
		}
		if json.Unmarshal([]byte(record.Fragment), &results) != nil || results.Commit == "" || len(results.Pages) == 0 {
			i.t.Fatal(record.Fragment)
		}
		for _, page := range results.Pages {
			if page.Observation != "viewed" {
				i.t.Fatal(record.Fragment)
			}
			id := strings.TrimPrefix(page.Target, "screen:")
			if page.State != "" {
				id += "/" + page.State
			}
			visited = append(visited, id)
		}
		if record.NextCursor == nil {
			break
		}
		if len(visited) > len(screens) {
			i.t.Fatal("sweep repeated a page")
		}
		sweep.Cursor = record.NextCursor
	}
	slices.Sort(visited)
	want := slices.Clone(screens)
	slices.Sort(want)
	if !slices.Equal(visited, want) {
		i.t.Fatal("unexpected review targets", visited, want)
	}
	type check struct {
		ID       string `json:"id"`
		Evidence string `json:"evidence"`
	}
	var checks []check
	for _, c := range acceptance.Checks("sprint/"+sprint, goal, "") {
		checks = append(checks, check{c.Id, "The drawing holds every page."})
	}
	verdict, err := json.Marshal(map[string]any{"pass": true, "checks": checks, "findings": []any{}})
	sqliteCheck(i.t, err)
	agent := start.GetStartAgent()
	i.event(&linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{AgentId: agent.AgentId, StartId: start.Id, RunId: i.machine.RunID, Turn: 1, ItemId: projectTestID(i.t),
		Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT, Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: string(verdict)}}}}})
	policy := agent.GetLaunchPolicy()
	i.event(&linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{AgentId: agent.AgentId, StartId: start.Id, RunId: i.machine.RunID, Turn: 1,
		Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: &webv1.ModelObservedSelection{ResolutionId: policy.GetResolutionId(),
			Selection: policy.GetApprovedModel().GetModel(), Placement: policy.GetPlacement()}}}})
}

// standInTools plays the design editor and the review browser. The server reads their addresses when it
// starts. It returns the picture of every page.
func standInTools(t *testing.T) []byte {
	t.Helper()
	picture := sitePicture(t)
	tools := http.NewServeMux()
	tools.Handle("POST /tool", drawingTools(picture))
	tools.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	var shot bytes.Buffer
	sqliteCheck(t, jpeg.Encode(&shot, image.NewGray(image.Rect(0, 0, 20, 20)), nil))
	tools.HandleFunc("POST /inspect", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AuditLinks, Screenshot bool
			Session                string
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || !req.AuditLinks || !req.Screenshot || req.Session != "" {
			http.Error(w, "missing isolated review", 400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"before": map[string]any{"elements": 3, "text": "A page of the site."}, "screenshot": shot.Bytes(), "picture": map[string]any{"scale": 1, "height": 950, "viewport": 950}, "audit": map[string]any{"total": 0, "checked": 0, "changed": false}})
	})
	stand := httptest.NewServer(tools)
	t.Cleanup(stand.Close)
	t.Setenv("LGTM_OPENPENCIL_TOOLS_URL", stand.URL)
	t.Setenv("LGTM_REVIEW_BROWSER_URL", stand.URL)
	return picture
}

// A whole import that keeps its 66 screens on Now. The owner permits the previews, a team agrees the
// screens, the lead captures and checks each one in the running application, and an independent review
// accepts them. Then the lead delivers and completes the import. The test stands in for the runner, for
// both browsers and for the design editor, and it writes the results of the discovery, of the guide and
// of the test run.
func TestWholeImportWithItsInterface(t *testing.T) {
	picture := standInTools(t)
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.checkouts.site = &importSite{picture: picture}
		i.write("UPDATE machines SET runs_agents=true,runs_previews=true WHERE id=$1", i.machine.ID)
		i.mapped()
		i.define(preparePreviews)
		i.approved(i.delivers("The guide describes the repository."), &linkv1.StatementSpec{Text: "The drawing shows the pages of the site.\n- [design-edit:design/import-interface.fig] The drawing holds each page with its states.",
			Scope: &linkv1.StatementScope{Cells: []*linkv1.StatementCell{{Component: "web", Part: webv1.ImportPart_IMPORT_PART_INTERFACE}}}})
		var sprint string
		i.read("SELECT id FROM sprints WHERE project_id=$1 AND number=2", []any{i.project}, &sprint)
		i.guided()
		i.open(false, true, webOnly, allSuites, 1)

		team := i.worker(&linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD, SprintId: &sprint, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Task: "Import the interface."}, proto.String("/work/team"))
		teamID := team.GetStartAgent().AgentId
		var ids []string
		var mocks []*linkv1.MockScreenRecord
		var screens []*linkv1.UiScreen
		for n := range siteScreens {
			id := fmt.Sprintf("page-%02d", n)
			ids = append(ids, id)
			mocks = append(mocks, &linkv1.MockScreenRecord{Id: id, Name: "Page " + id, Kind: linkv1.ScreenKind_SCREEN_KIND_DESKTOP, Path: "design/mockups/" + id + ".html"})
			screens = append(screens, &linkv1.UiScreen{Route: siteRoute(n), SourcePath: "web/routes.ts", States: []string{"Default"}, ScreenIds: []string{id}})
		}
		move := func(phase, output string) {
			t.Helper()
			reply := i.tool(team, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_MoveSprint{MoveSprint: &linkv1.MoveSprintRequest{SprintId: sprint, ToPhaseId: phase, Output: output}}})
			if refusal := reply.GetRefusal(); refusal != nil {
				t.Fatalf("The team cannot move to %s: %s", phase, refusal.Sentence)
			}
		}
		move("decompose", "The site has 66 pages.\nScreens: "+strings.Join(ids, ", ")+"\nScreen path: * = web")
		move("execute", "Solo: One drawing needs one author.")

		preview := i.preview()
		declared := map[string]string{}
		for offset := uint32(0); ; {
			result := i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_RecordUiInventory{RecordUiInventory: &linkv1.RecordUiInventoryRequest{Cell: "web", Screens: screens, Offset: offset}}}).GetRecordUiInventory()
			for _, item := range result.Items {
				declared[item.Route] = item.Key
			}
			if offset = result.NextOffset; offset == 0 {
				break
			}
		}
		if len(declared) != siteScreens {
			t.Fatalf("The import declared %d pages.", len(declared))
		}
		page := func(n int) *linkv1.CallToolRequest {
			return &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_CaptureUiPage{CaptureUiPage: &linkv1.CaptureUiPageRequest{
				Key: declared[siteRoute(n)], PreviewId: preview, Script: &linkv1.UiPageScript{Route: siteRoute(n)}}}}
		}
		capture := func(n int) {
			t.Helper()
			i.call(page(n))
		}
		// A machine that loses its answers loses no page, and the lead hears what happened.
		site := i.checkouts.site
		capture(0)
		for _, c := range []struct {
			want string
			lost func(*linkv1.MachineCall) bool
		}{
			{"The machine did not say whether the design file exists. Try again.", func(c *linkv1.MachineCall) bool { return c.GetReadFile() != nil }},
			{"The machine did not confirm that it saved the drawing. Try again.", func(c *linkv1.MachineCall) bool { return c.GetWriteFile() != nil }},
		} {
			site.lose(c.lost)
			if got := i.tool(i.lead, page(1)).GetRefusal().GetSentence(); got != c.want {
				t.Fatalf("The lead hears %q, want %q.", got, c.want)
			}
		}
		site.lose(nil)
		runList := func(tool, id string, first, end int) {
			t.Helper()
			list := agentactions.UIList{ID: id, Preview: preview}
			for n := first; n < end; n++ {
				state := agentactions.UIState{Key: declared[siteRoute(n)]}
				if tool == "capture_ui_page" {
					state.Script = &linkv1.UiPageScript{Route: siteRoute(n)}
				}
				list.States = append(list.States, state)
			}
			data, err := json.Marshal(list)
			if err != nil {
				t.Fatal(err)
			}
			request := &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_Openpencil{Openpencil: &linkv1.OpenPencilRequest{Operation: "call", Tool: tool, ArgumentsJson: string(data)}}}
			i.call(request)
			deadline := time.Now().Add(90 * time.Second)
			for {
				var status string
				i.read("SELECT status FROM ui_lists WHERE project_id=$1 AND list_id=$2", []any{i.project, id}, &status)
				if status == "finished" {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal(id, status)
				}
				time.Sleep(50 * time.Millisecond)
			}
			if result := i.call(request).GetOpenpencil().GetResultJson(); !strings.Contains(result, fmt.Sprintf(`"passed_count":%d`, end-first)) {
				t.Fatal(result)
			}
		}
		runList("capture_ui_page", "site", 1, siteScreens-1)
		i.refused()
		capture(siteScreens - 1)
		drawing := site.saved()
		for n := range siteScreens {
			if count := bytes.Count(drawing, []byte(siteRoute(n)+"\n")); count != 1 {
				t.Fatalf("The drawing holds page %d %d times.", n, count)
			}
		}
		runList("check_ui_item", "final", 0, siteScreens)
		i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_RecordDesign{RecordDesign: &linkv1.RecordDesignRequest{File: "design/import-interface.fig", Commit: strings.Repeat("b", 40)}}})
		for at := 0; at < siteScreens; at += 40 {
			i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_RecordMocks{RecordMocks: &linkv1.RecordMocksRequest{
				Commit: strings.Repeat("b", 40), DesignFile: "design/import-interface.fig", Screens: mocks[at:min(at+40, siteScreens)], AddToRecord: at > 0}}})
		}
		move("collect", "The drawing holds the 66 pages.")
		move("verify", "The drawing holds the 66 pages.")
		i.review(sprint, teamID, ids)
		var phase, answer string
		i.read("SELECT phase_id,(SELECT text FROM sprint_outputs WHERE sprint_id=s.id ORDER BY number DESC LIMIT 1) FROM sprints s WHERE id=$1", []any{sprint}, &phase, &answer)
		if phase != "done" {
			t.Fatalf("The review left the deliverable in %s: %s", phase, answer)
		}
		i.open(false, true, nil, allSuites, 0)
		i.tested()
		i.open(false, true, nil, nil, 0)
		i.deliver()
		i.open(false, false, nil, nil, 0)
		if refusal := i.finish().GetRefusal(); refusal != nil {
			t.Fatalf("The lead cannot complete the import: %s", refusal.Sentence)
		}
		if left := i.status(webv1.ImportStatus_IMPORT_STATUS_COMPLETE); left.GetArchitecture() || left.GetDelivery() || len(left.GetCells()) > 0 || left.GetMissingScreenCount() > 0 {
			t.Fatalf("The complete import leaves %v.", left)
		}
	})
}

// rest ends the running turn of an agent. The messages that wait for it start its next turn.
func (i *wholeImport) rest(start *linkv1.Command) (working bool) {
	i.t.Helper()
	agent := start.GetStartAgent()
	var turn uint64
	i.read("SELECT coalesce(active_turn,0) FROM agents WHERE id=$1", []any{agent.AgentId}, &turn)
	if turn == 0 {
		return false
	}
	policy := agent.GetLaunchPolicy()
	i.event(&linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{AgentId: agent.AgentId, StartId: start.Id, RunId: i.machine.RunID, Turn: turn,
		Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: &webv1.ModelObservedSelection{ResolutionId: policy.GetResolutionId(),
			Selection: policy.GetApprovedModel().GetModel(), Placement: policy.GetPlacement()}}}})
	return true
}

// site starts the application in the checkout of an agent.
func (i *wholeImport) site(start *linkv1.Command, port uint32) string {
	i.t.Helper()
	reply := i.tool(start, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartImportPreview{StartImportPreview: &linkv1.StartImportPreviewRequest{
		Name: fmt.Sprintf("site-%d", port), Component: "web", Command: "go run ./web", Port: port}}})
	id := reply.GetStartImportPreview().GetPreviewId()
	if id == "" {
		i.t.Fatalf("The preview did not start: %v", reply)
	}
	command := i.next(func(c *linkv1.Command) bool { return c.GetRunPreview().GetPreviewId() == id })
	i.event(&linkv1.Event{Report: &linkv1.Event_PreviewObserved{PreviewObserved: &linkv1.PreviewObserved{PreviewId: id, State: linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING}}})
	i.done(command)
	return id
}

// Three interface teams draw into one shared drawing, and the mockup record names the states of their
// screens. Only checks of the registered file count for delivery. No review may ask a team for the states of
// another one, the Import lead hears once which states it has to check at the end, and its checks open no
// review again. The teams finish one after the other, or all captures come first and the reviews follow
// in the opposite order. In the second division of the work the first team draws the components that the
// screens of the other two share, and all three link their components.
func TestImportWithThreeInterfaceTeams(t *testing.T) {
	picture := standInTools(t)
	for _, order := range []string{"one after the other", "the first team last"} {
		for _, work := range []string{"screens", "shared components"} {
			t.Run(work+", "+order, func(t *testing.T) {
				wholeServers(t, func(t *testing.T, w wholeServer) {
					i := startWholeImport(t, w)
					i.checkouts.site = &importSite{picture: picture}
					i.threeTeams(order == "the first team last", work == "shared components")
				})
			})
		}
	}
}

func (i *wholeImport) threeTeams(firstLast, shared bool) {
	t := i.t
	const drawing = "design/import-interface.fig"
	i.write("UPDATE machines SET runs_agents=true,runs_previews=true WHERE id=$1", i.machine.ID)
	i.mapped()
	i.define(preparePreviews)
	work := []*linkv1.StatementSpec{i.delivers("The guide describes the repository.")}
	for n := range 3 {
		text := fmt.Sprintf("The drawing shows part %d of the site.\n- [design-edit:%s] The drawing holds each page with its states.", n+1, drawing)
		if shared {
			for page := 2 * n; n > 0 && page < 2*n+2; page++ {
				text += fmt.Sprintf("\n- [screen:page-%02d] The page opens.", page)
			}
			text += "\n- [components:linked] Each component has its source, its demo and its screens."
		}
		work = append(work, &linkv1.StatementSpec{Text: text,
			Scope: &linkv1.StatementScope{Cells: []*linkv1.StatementCell{{Component: "web", Part: webv1.ImportPart_IMPORT_PART_INTERFACE}}}})
	}
	i.approved(work...)
	i.guided()

	type interfaceTeam struct {
		sprint, id string
		start      *linkv1.Command
		// screens are the agreed screens, and keys the declared states.
		screens, keys []string
	}
	states := []string{"Default", "Empty"}
	call := func(start *linkv1.Command, request *linkv1.CallToolRequest) *linkv1.CallToolResponse {
		t.Helper()
		reply := i.tool(start, request)
		if refusal := reply.GetRefusal(); refusal != nil {
			t.Fatalf("%T was refused: %s", request.Tool, refusal.Sentence)
		}
		return reply
	}
	port := uint32(4310)
	preview := func(start *linkv1.Command) string {
		t.Helper()
		port++
		return i.site(start, port)
	}
	check := func(start *linkv1.Command, preview, key string) {
		t.Helper()
		result := call(start, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_CheckUiItem{CheckUiItem: &linkv1.CheckUiItemRequest{Key: key, PreviewId: preview}}}).GetCheckUiItem()
		if !result.GetPlacementOk() || !result.GetVisualOk() || !result.GetInteractionOk() {
			t.Fatalf("The check of %s says %v.", key, result)
		}
	}
	register := func() {
		t.Helper()
		i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_RecordDesign{RecordDesign: &linkv1.RecordDesignRequest{File: drawing, Commit: strings.Repeat("b", 40)}}})
	}
	move := func(team *interfaceTeam, phase, output string) {
		t.Helper()
		call(team.start, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_MoveSprint{MoveSprint: &linkv1.MoveSprintRequest{SprintId: team.sprint, ToPhaseId: phase, Output: output}}})
	}
	phases := func() string {
		t.Helper()
		var at []string
		for n := 2; n <= 4; n++ {
			var phase string
			i.read("SELECT phase_id FROM sprints WHERE project_id=$1 AND number=$2", []any{i.project, n}, &phase)
			at = append(at, phase)
		}
		return strings.Join(at, " ")
	}

	// Three team leads work in parallel with the lead and a reviewer.
	// Model a fresh load sample before each burst of fixture starts.
	capacity := func() {
		i.write("UPDATE link_connections SET resource_window=8,worker_cores=16,load_at=clock_timestamp(),cpu_percent=10,memory_percent=20,disk_pressure_percent=0 WHERE machine_id=$1", i.machine.ID)
	}
	capacity()
	var teams []*interfaceTeam
	for n := range 3 {
		team := &interfaceTeam{}
		i.read("SELECT id FROM sprints WHERE project_id=$1 AND number=$2", []any{i.project, n + 2}, &team.sprint)
		team.start = i.worker(&linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD, SprintId: &team.sprint, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Task: "Import a part of the interface."}, proto.String(fmt.Sprintf("/work/team-%d", n+1)))
		team.id = team.start.GetStartAgent().AgentId
		for page := 2 * n; page < 2*n+2; page++ {
			team.screens = append(team.screens, fmt.Sprintf("page-%02d", page))
		}
		inventory := "Two pages.\nScreens: " + strings.Join(team.screens, ", ")
		if shared && n == 0 {
			team.screens = nil
			inventory = "Two components.\nScreens: page-02, page-03, page-04, page-05\nComponents: button, header"
		}
		move(team, "decompose", inventory+"\nScreen path: * = web")
		move(team, "execute", "Solo: One drawing needs one author.")
		teams = append(teams, team)
	}
	// draw is the work of one team: the agreed states, the captures and the passed checks.
	draw := func(n int) {
		t.Helper()
		team := teams[n]
		var mocks []*linkv1.MockScreenRecord
		var screens []*linkv1.UiScreen
		for _, id := range team.screens {
			mocks = append(mocks, &linkv1.MockScreenRecord{Id: id, Name: "Page " + id, Kind: linkv1.ScreenKind_SCREEN_KIND_DESKTOP, Path: "design/mockups/" + id + ".html",
				States: []*linkv1.MockStateRecord{{Name: "Empty", Path: "design/mockups/" + id + "-empty.html"}}})
			screens = append(screens, &linkv1.UiScreen{Route: "/" + id, SourcePath: "web/routes.ts", States: states, ScreenIds: []string{id}})
		}
		var controls []*linkv1.MockComponentRecord
		var components []*linkv1.UiComponent
		if shared {
			// The components come before the screens that use them. Only the last team uses the header.
			controls = append(controls, &linkv1.MockComponentRecord{Id: "button", Name: "Button", SourcePath: "web/button.ts", DemoPath: "design/mockups/button.html", ScreenIds: team.screens})
			if n != 1 {
				controls = append(controls, &linkv1.MockComponentRecord{Id: "header", Name: "Header", SourcePath: "web/header.ts", DemoPath: "design/mockups/header.html", ScreenIds: team.screens})
			}
			if n == 0 {
				for _, name := range []string{"Button", "Header"} {
					components = append(components, &linkv1.UiComponent{SourcePath: "web/routes.ts", Name: name, States: states})
				}
			}
		}
		call(team.start, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_RecordMocks{RecordMocks: &linkv1.RecordMocksRequest{Commit: strings.Repeat("b", 40), Screens: mocks, Components: controls, AddToRecord: true}}})
		running := preview(team.start)
		for _, item := range call(team.start, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_RecordUiInventory{RecordUiInventory: &linkv1.RecordUiInventoryRequest{Cell: "web", Screens: screens, Components: components}}}).GetRecordUiInventory().Items {
			team.keys = append(team.keys, item.Key)
			script := &linkv1.UiPageScript{Route: item.Route}
			if item.Route == "" {
				script.Route, script.Selector = siteRoute(0), "button"
			}
			call(team.start, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_CaptureUiPage{CaptureUiPage: &linkv1.CaptureUiPageRequest{Key: item.Key, PreviewId: running, Script: script}}})
		}
		if len(team.keys) != 4 {
			t.Fatalf("The team declared %d states.", len(team.keys))
		}
		for _, key := range team.keys {
			check(team.start, running, key)
		}
	}
	submit := func(n int) {
		t.Helper()
		register()
		move(teams[n], "collect", "The drawing holds two pages.")
		move(teams[n], "verify", "The drawing holds two pages.")
	}
	reviews := 0
	review := func(n int) {
		t.Helper()
		var opened []string
		for _, id := range teams[n].screens {
			opened = append(opened, id, id+"/Empty")
		}
		if shared {
			if opened = append(opened, "demo:button"); n != 1 {
				opened = append(opened, "demo:header")
			}
		}
		capacity()
		i.review(teams[n].sprint, teams[n].id, opened)
		reviews++
		var phase, answer string
		i.read("SELECT phase_id,(SELECT text FROM sprint_outputs WHERE sprint_id=s.id ORDER BY number DESC LIMIT 1) FROM sprints s WHERE id=$1", []any{teams[n].sprint}, &phase, &answer)
		if phase != "done" {
			t.Fatalf("The review of team %d left its deliverable in %s: %s", n+1, phase, answer)
		}
		if done := strings.Count(phases(), "done"); done != reviews {
			t.Fatalf("After %d reviews the deliverables are %s.", reviews, phases())
		}
	}
	if firstLast {
		for n := range teams {
			draw(n)
		}
		for n := range teams {
			submit(n)
		}
		for n := len(teams) - 1; n >= 0; n-- {
			review(n)
		}
	} else {
		for n := range teams {
			draw(n)
			submit(n)
			review(n)
		}
	}
	i.tested()

	// After its next turns the lead hears which states of the earlier teams it has to check.
	var count int
	var text string
	for turns := 0; count == 0; turns++ {
		// A later part of the mockup record repeats the review of the components, which is issue 2736.
		if at := strings.Fields(phases()); shared && slices.Contains(at, "verify") {
			reviews = strings.Count(phases(), "done")
			review(slices.Index(at, "verify"))
		}
		if working := i.rest(teams[0].start) || i.rest(teams[1].start) || i.rest(teams[2].start) || i.rest(i.lead); !working || turns == 40 {
			t.Fatalf("The lead never heard about its checks. The deliverables are %s.", phases())
		}
		i.read("SELECT count(*),coalesce(max(text),'') FROM thread_items WHERE agent_id=$1 AND kind='user' AND text LIKE '%check_ui_item with its preview_id%'", []any{i.lead.GetStartAgent().AgentId}, &count, &text)
	}
	if at := phases(); count != 1 || at != "done done done" {
		t.Fatalf("The lead heard about its checks %d times, and the deliverables are %s.", count, at)
	}
	running := preview(i.lead)
	for _, team := range teams {
		for _, key := range team.keys {
			// Only the last capture is followed by the checks of its own team.
			if named := strings.Contains(text, key); named != (team != teams[2]) {
				t.Fatalf("The lead heard about the state %s of %s: %t\n%s", key, team.screens, named, text)
			}
			check(i.lead, running, key)
		}
	}
	register()
	i.deliver()
	if at := phases(); at != "done done done" {
		t.Fatal("The delivery opened a review again.", at)
	}
	var questions, answered int
	i.read("SELECT count(*),count(*) FILTER (WHERE NOT open) FROM requests WHERE project_id=$1 ", []any{i.project}, &questions, &answered)
	if questions != answered {
		t.Fatalf("The owner has %d open questions.", questions-answered)
	}
	if refusal := i.finish().GetRefusal(); refusal != nil {
		t.Fatalf("The lead cannot complete the import: %s", refusal.Sentence)
	}
}
