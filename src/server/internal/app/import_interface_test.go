package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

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
			data = []byte("export const routes = [" + strings.Join(routes, ", ") + "]")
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
				Action  string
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
		case call.Arguments.Action == "check":
			result(map[string]any{"placement": true, "interaction": true, "renders": [][]byte{picture}})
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
	id := i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartWorker{StartWorker: request}}).GetStartWorker().GetWorkerId()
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
// in. It opens each screen in the isolated browser and accepts every check.
func (i *wholeImport) review(sprint, team string, screens []string) {
	i.t.Helper()
	question := i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_AskOwner{AskOwner: &linkv1.AskOwnerRequest{Question: "May the author's vendor review the interface?",
		SameVendorReview: true, ReviewedSubjectId: team, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM}}}).GetAskOwner().GetRequestId()
	_, err := i.requests.AnswerRequest(i.t.Context(), projectRequest(&webv1.AnswerRequestRequest{RequestId: question, Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}}, i.key()))
	sqliteCheck(i.t, err)
	var grant, goal string
	i.read("SELECT max(id) FROM model_policy_grants", nil, &grant)
	i.read("SELECT goal FROM sprints WHERE id=$1", []any{sprint}, &goal)
	start := i.worker(&linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_REVIEWER, ReviewedSubjectId: team, UserModelGrantId: &grant,
		WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, ComplexityReason: "It has one drawing.", Task: "Review the interface."}, nil)
	for _, screen := range screens {
		reply := i.tool(start, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordRequest{Kind: "preview", ScreenId: &screen}}})
		if refusal := reply.GetRefusal(); refusal != nil {
			i.t.Fatalf("The reviewer cannot open %s: %s", screen, refusal.Sentence)
		}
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

// A whole import that keeps its 66 screens on Now. The owner permits the previews, a team agrees the
// screens, the lead captures and checks each one in the running application, and an independent review
// accepts them. Then the lead delivers and completes the import. The test stands in for the runner, for
// both browsers and for the design editor, and it writes the results of the discovery, of the guide and
// of the test run.
func TestWholeImportWithItsInterface(t *testing.T) {
	// The server reads the addresses of the design editor and of the review browser when it starts.
	picture := sitePicture(t)
	tools := http.NewServeMux()
	tools.Handle("POST /tool", drawingTools(picture))
	tools.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	tools.HandleFunc("POST /inspect", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"before":{"elements":3,"text":"A page of the site."}}`))
	})
	stand := httptest.NewServer(tools)
	t.Cleanup(stand.Close)
	t.Setenv("LGTM_OPENPENCIL_TOOLS_URL", stand.URL)
	t.Setenv("LGTM_REVIEW_BROWSER_URL", stand.URL)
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
		for n := 1; n < siteScreens-1; n++ {
			capture(n)
		}
		i.refused()
		capture(siteScreens - 1)
		drawing := site.saved()
		for n := range siteScreens {
			if count := bytes.Count(drawing, []byte(siteRoute(n)+"\n")); count != 1 {
				t.Fatalf("The drawing holds page %d %d times.", n, count)
			}
		}
		for n := range siteScreens {
			result := i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_CheckUiItem{CheckUiItem: &linkv1.CheckUiItemRequest{Key: declared[siteRoute(n)]}}}).GetCheckUiItem()
			if !result.GetPlacementOk() || !result.GetVisualOk() || !result.GetInteractionOk() {
				t.Fatalf("The check of page %d says %v.", n, result)
			}
		}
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
