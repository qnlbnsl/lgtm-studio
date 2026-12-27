package agents

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testsource"
)

func TestWriteEndResultImportScopeReady(t *testing.T) {
	t.Parallel()
	confirmation, refusal := toolRequest("write_end_result", json.RawMessage(`{"import_scope_ready":true}`))
	if refusal != "" || !confirmation.GetWriteEndResult().GetImportScopeReady() {
		t.Fatal(confirmation, refusal)
	}
	declared, refusal := toolRequest("write_end_result", json.RawMessage(`{"statements":[{"number":1,"text":"The guide.","scope":{"guide":true,"cells":[{"component":"src/web","part":"tests"},{"component":"src/web","part":"interface"}]}}]}`))
	scope := declared.GetWriteEndResult().GetStatements()[0].GetScope()
	if refusal != "" || !scope.GetGuide() || len(scope.GetCells()) != 2 || scope.Cells[0].Part != web.ImportPart_IMPORT_PART_TESTS || scope.Cells[1].Part != web.ImportPart_IMPORT_PART_INTERFACE {
		t.Fatal(declared, refusal)
	}
	for _, scope := range []string{`{"cells":[{"component":"src/web","part":"workspace"}]}`, `{"other":"The rest."}`} {
		if _, refusal := toolRequest("write_end_result", json.RawMessage(`{"statements":[{"text":"The guide.","scope":`+scope+`}]}`)); refusal == "" {
			t.Fatal("the tool accepted the scope " + scope)
		}
	}
	draft, refusal := toolRequest("write_end_result", json.RawMessage(`{"statements":[{"text":"Document the product."}]}`))
	if refusal != "" || draft.GetWriteEndResult() == nil || draft.GetWriteEndResult().GetImportScopeReady() {
		t.Fatal(draft, refusal)
	}
}

func TestImportToolScopeAndResults(t *testing.T) {
	t.Parallel()
	importing := startToolScope(withTools(&link.StartAgent{ToolSet: link.AgentToolSet_AGENT_TOOL_SET_LEAD, ImportLead: true}))
	team := startToolScope(withTools(&link.StartAgent{ToolSet: link.AgentToolSet_AGENT_TOOL_SET_LEAD, ImportLead: true, TeamLead: true}))
	worker := startToolScope(withTools(&link.StartAgent{ToolSet: link.AgentToolSet_AGENT_TOOL_SET_WORKER, ImportWorker: true}))
	for _, tool := range []string{"run_tests", "read_test_run"} {
		if !slices.Contains(importing.names(), tool) || slices.Contains(team.names(), tool) || slices.Contains(worker.names(), tool) {
			t.Fatalf("Only the import project lead can use %s", tool)
		}
	}
	ordinary := startToolScope(withTools(&link.StartAgent{ToolSet: link.AgentToolSet_AGENT_TOOL_SET_LEAD}))
	for _, tool := range []string{"write_end_result", "ask_owner", "start_worker", "run_tests"} {
		if !slices.Contains(importing.names(), tool) {
			t.Fatal(tool)
		}
		requireToolDefinition(t, tool)
	}
	for _, name := range []string{"start_import_preview", "defer_import_baseline", "read_import_extras", "finish_import", "set_read_up"} {
		if !slices.Contains(importing.names(), name) || slices.Contains(ordinary.names(), name) {
			t.Fatal(name)
		}
		requireToolDefinition(t, name)
		calls := codexCalls{open: map[string]string{"action": name}}
		if !calls.approves(acpPermission{callID: "action", mcpApproval: true}, importing.names()) || calls.approves(acpPermission{callID: "action", mcpApproval: true}, ordinary.names()) {
			t.Fatal(name)
		}
	}
	req, refusal := toolRequest("set_read_up", json.RawMessage(`{"text":"One site with shared libraries.","single_product":true}`))
	if refusal != "" || !req.GetSetReadUp().GetSingleProduct() {
		t.Fatal(req, refusal)
	}
	req, refusal = toolRequest("finish_import", json.RawMessage(`{"session_report":"Guide reviewed."}`))
	if refusal != "" || req.GetFinishImport().GetSessionReport() != "Guide reviewed." || slices.Contains(team.names(), "finish_import") || slices.Contains(worker.names(), "finish_import") {
		t.Fatal(req, refusal)
	}
	req, refusal = toolRequest("finish_import", json.RawMessage(`{"session_report":"Done.","retrospective":{"outcome":"A timeout","improvement":"Set a deadline","category":"rule"}}`))
	if lesson := req.GetFinishImport().GetRetrospective(); refusal != "" || lesson.GetImprovement() != "Set a deadline" || lesson.GetCategory() != "rule" {
		t.Fatal(req, refusal)
	}
	req, refusal = toolRequest("finish_import", json.RawMessage(`{"session_report":"Done.","no_lesson":"Nothing new."}`))
	if refusal != "" || req.GetFinishImport().GetNoLesson() != "Nothing new." {
		t.Fatal(req, refusal)
	}
	both := `{"session_report":"Done.","no_lesson":"None.","retrospective":{"outcome":"A","improvement":"B"}}`
	if req, why := toolRequest("finish_import", json.RawMessage(both)); why == "" {
		t.Fatal("Both kinds of lesson were accepted: ", req)
	}
	if _, why := toolRequest("finish_import", json.RawMessage(`{"status":"complete","session_report":"Guide reviewed."}`)); why == "" {
		t.Fatal("The lead chose its own status.")
	}
	req, refusal = toolRequest("read_import_extras", json.RawMessage(`{}`))
	if refusal != "" || req.GetReadImportExtras() == nil {
		t.Fatal(req, refusal)
	}
	if _, why := toolRequest("read_import_extras", json.RawMessage(`{"project_id":"other"}`)); why == "" {
		t.Fatal("cross-project lookup allowed")
	}
	cells := []*web.ImportExtraChoice{
		{Component: "web", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: web.ImportExtraChoice_TIMING_NOW},
		{Component: "web", Part: web.ImportPart_IMPORT_PART_INTERFACE, Timing: web.ImportExtraChoice_TIMING_AS_YOU_GO},
		{Component: "kit", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: web.ImportExtraChoice_TIMING_SKIP},
	}
	for _, staged := range []bool{false, true} {
		reply := &link.CallToolResponse{Result: &link.CallToolResponse_ReadImportExtras{ReadImportExtras: &link.ReadImportExtrasResult{TestingCandidate: staged, Extras: &web.ImportExtras{Cells: cells}}}}
		got := toolResultText(t, reply)
		for _, value := range []string{"now", "as_you_go", "skip"} {
			if !strings.Contains(got, `"timing":"`+value+`"`) {
				t.Fatal(got)
			}
		}
		if !strings.Contains(got, fmt.Sprintf(`"testing_candidate":%t`, staged)) {
			t.Fatal("Missing testing candidate", got)
		}
	}
	req, refusal = toolRequest("ask_owner", json.RawMessage(`{"question":"Which product is active?","import_choice":"products","options":[{"label":"Site","description":"The active product.","component_paths":["apps/web","packages/ui"]},{"label":"Legacy","description":"Retired.","component_paths":["legacy","packages/ui"]}],"active_products":["Site"]}`))
	if refusal != "" || len(req.GetAskOwner().GetOptions()) != 2 || !slices.Equal(req.GetAskOwner().Options[0].ComponentPaths, []string{"apps/web", "packages/ui"}) {
		t.Fatal(req, refusal)
	}
	req, refusal = toolRequest("run_tests", json.RawMessage(`{"scope":"all","suites":["frontend"]}`))
	if refusal != "" || !slices.Equal(req.GetRunTests().GetSuites(), []string{"frontend"}) {
		t.Fatal(req, refusal)
	}
	req, refusal = toolRequest("start_import_preview", json.RawMessage(`{"name":"UI","component":"web","command":"npm start","port":5100}`))
	if refusal != "" || req.GetStartImportPreview().GetPort() != 5100 || req.GetStartImportPreview().GetComponent() != "web" {
		t.Fatal(req, refusal)
	}
	if _, why := toolRequest("start_import_preview", json.RawMessage(`{"name":"UI","component":"web","command":"npm start","port":5100,"machine_id":"other"}`)); why == "" {
		t.Fatal("The agent selected a different machine.")
	}
	result := &link.CallToolResponse{Result: &link.CallToolResponse_StartImportPreview{StartImportPreview: &link.StartImportPreviewResult{PreviewId: "one", State: "starting"}}}
	if got := toolResultText(t, result); got != `{"preview_id":"one","state":"starting"}` {
		t.Fatal(got)
	}
	req, refusal = toolRequest("defer_import_baseline", json.RawMessage(`{"commit":"head"}`))
	if refusal != "" || req.GetDeferImportBaseline().GetCommit() != "head" {
		t.Fatal(req, refusal)
	}
	result.Result = &link.CallToolResponse_DeferImportBaseline{DeferImportBaseline: &link.DeferImportBaselineResult{}}
	if got := toolResultText(t, result); got != `{"deferred":true}` {
		t.Fatal(got)
	}
}

func TestManagedPreviewToolFailure(t *testing.T) {
	f := &web.ImportPreviewFailure{PreviewId: "p", Reason: web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE, Sentence: "Port in use."}
	refusal := toolResult(&link.CallToolResponse{Result: &link.CallToolResponse_Refusal{Refusal: &link.ToolRefusal{PreviewFailure: f, Sentence: f.Sentence}}})
	if refusal["isError"] != true || !strings.Contains(fmt.Sprint(refusal["content"]), `"reason":"port_in_use"`) {
		t.Fatal(refusal)
	}
	for _, reply := range []*link.CallToolResponse{
		{Result: &link.CallToolResponse_StartImportPreview{StartImportPreview: &link.StartImportPreviewResult{State: "failed", PreviewFailure: f}}},
		{Result: &link.CallToolResponse_ReadImportExtras{ReadImportExtras: &link.ReadImportExtrasResult{PreviewFailure: f}}},
	} {
		if got := toolResultText(t, reply); !strings.Contains(got, `"reason":"port_in_use"`) {
			t.Fatal(got)
		}
	}
}

func TestImportOversizedSnapshotReport(t *testing.T) {
	t.Parallel()
	if _, refusal := toolRequest("run_tests", json.RawMessage(`{"source_preparation_failure":"too_large"}`)); refusal == "" {
		t.Fatal("An agent could inject a snapshot failure.")
	}
	head := strings.Repeat("a", 40)
	req := &link.RunTestsRequest{Scope: link.TestScope_TEST_SCOPE_ALL, Commit: &head}
	if err := attachTestSource(t.Context(), req, false, nil, testsource.ErrTooLarge); !errors.Is(err, testsource.ErrTooLarge) || req.SourcePreparationFailure != "" {
		t.Fatal(err, req)
	}
	if err := attachTestSource(t.Context(), req, true, nil, testsource.ErrTooLarge); err != nil || req.SourcePreparationFailure != "too_large" || req.Source != nil {
		t.Fatal(err, req)
	}
	if err := attachTestSource(t.Context(), req, true, &link.TestSource{Commit: &head}, nil); err != nil || req.SourcePreparationFailure != "" || req.Source == nil {
		t.Fatal(err, req)
	}
}

func TestPreviewStyleArguments(t *testing.T) {
	t.Parallel()
	req, why := toolRequest("read_design_record", json.RawMessage(`{"kind":"preview","preview_id":"demo","style_selector":":root","style_properties":["--control","color"],"color_scheme":"dark","style_attributes":{"data-density":"regular","data-theme":"dark"}}`))
	p := req.GetReadDesignRecord()
	if why != "" || p.GetStyleSelector() != ":root" || p.GetColorScheme() != "dark" || !slices.Equal(p.StyleProperties, []string{"--control", "color"}) || p.StyleAttributes["data-density"] != "regular" {
		t.Fatalf("preview request %v refused %s", p, why)
	}
	for _, v := range []string{`"data-theme"`, `{"data-density":true}`, `{"data-density":null}`} {
		if _, why := toolRequest("read_design_record", json.RawMessage(`{"kind":"preview","preview_id":"demo","style_attributes":`+v+`}`)); why == "" {
			t.Fatalf("invalid attributes %s", v)
		}
	}
}

func TestImportLeadProductsChecklistLimit(t *testing.T) {
	t.Parallel()
	var options []map[string]any
	var labels []string
	for i := range 9 {
		label := fmt.Sprintf("p%d", i)
		labels = append(labels, label)
		options = append(options, map[string]any{"label": label, "description": "Active.", "component_paths": []string{"clients/" + label}})
	}
	raw, err := json.Marshal(map[string]any{"question": "Which products?", "import_choice": "products", "options": options, "active_products": labels})
	if err != nil {
		t.Fatal(err)
	}
	req, refusal := toolRequest("ask_owner", raw)
	if refusal != "" || len(req.GetAskOwner().GetOptions()) != 9 || !slices.Equal(req.GetAskOwner().GetActiveProducts(), labels) {
		t.Fatal(req, refusal)
	}
	for _, importing := range []bool{true, false} {
		scope := testScope{toolSet: link.AgentToolSet_AGENT_TOOL_SET_LEAD, importLead: importing}.scope()
		want := 8
		if importing {
			want = 32
		}
		for _, tool := range scope.definitions() {
			if tool["name"] == "ask_owner" {
				props := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
				for _, field := range []string{"active_products", "options"} {
					if got := props[field].(map[string]any)["maxItems"]; got != want {
						t.Fatalf("%s limit %v, want %d", field, got, want)
					}
				}
			}
		}
	}
}

// The team lead of an import asks the owner only to allow the reviewer of a review task.
func TestImportTeamLeadAsksForAReviewer(t *testing.T) {
	t.Parallel()
	scope := testScope{toolSet: link.AgentToolSet_AGENT_TOOL_SET_LEAD, importLead: true, teamLead: true}.scope()
	for _, tool := range scope.definitions() {
		if tool["name"] != "ask_owner" {
			continue
		}
		schema := tool["inputSchema"].(map[string]any)
		properties := slices.Sorted(maps.Keys(schema["properties"].(map[string]any)))
		if want := []string{"header", "question", "rationale", "references", "same_vendor_review", "task_id"}; !slices.Equal(properties, want) {
			t.Fatalf("ask_owner offers %v, want %v.", properties, want)
		}
		if required := schema["required"].([]string); !slices.Equal(required, []string{"question", "task_id", "same_vendor_review"}) {
			t.Fatalf("ask_owner requires %v.", required)
		}
		return
	}
	t.Fatal("The team lead of an import has no ask_owner.")
}

func TestImportTeamWorkerPolicy(t *testing.T) {
	t.Parallel()
	scope := testScope{toolSet: link.AgentToolSet_AGENT_TOOL_SET_LEAD, importLead: true, teamLead: true}.scope()
	for _, tool := range scope.definitions() {
		if tool["name"] != "start_worker" {
			continue
		}
		description := tool["description"].(string)
		for _, rule := range []string{"assignment policy", "user_model_grant_id", "fallback_harnesses", "vendor"} {
			if !strings.Contains(description, rule) {
				t.Errorf("Missing %s in start_worker", rule)
			}
		}
		for _, args := range []string{`{"role":"builder","task_id":"build"}`, `{"role":"reviewer","task_id":"review","permission_level":"read_only"}`} {
			req, why := toolRequest("start_worker", json.RawMessage(args))
			w := req.GetStartWorker()
			if why != "" || w.GetTaskId() == "" || w.GetHarness() != "" || w.ModelId != nil || w.EffortId != nil || len(w.FallbackHarnesses) != 0 || w.UserModelGrantId != nil {
				t.Fatalf("Unexpected launch for %s: %v %s", args, w, why)
			}
		}
		return
	}
	t.Fatal("Missing start_worker")
}

func TestImportInventoryMoveOutput(t *testing.T) {
	t.Parallel()
	for _, importing := range []bool{true, false} {
		scope := startToolScope(withTools(&link.StartAgent{ToolSet: link.AgentToolSet_AGENT_TOOL_SET_LEAD, ImportLead: importing, TeamLead: true}))
		found := false
		for _, def := range scope.definitions() {
			if def["name"] != "move_sprint" {
				continue
			}
			found = true
			properties := def["inputSchema"].(map[string]any)["properties"].(map[string]any)
			output := properties["output"].(map[string]any)
			if importing {
				if output["maxLength"] != 8192 || !strings.Contains(output["description"].(string), "Screen path: #1") {
					t.Fatal(output)
				}
			} else if output["maxLength"] != 4096 {
				t.Fatal(output)
			}
		}
		if !found {
			t.Fatal("missing move_sprint")
		}
	}
	text := strings.Repeat("a", 8192)
	args, _ := json.Marshal(map[string]string{"sprint_id": "s", "to_phase_id": "decompose", "output": text})
	move, refusal := toolRequest("move_sprint", args)
	if refusal != "" || move.GetMoveSprint().GetOutput() != text {
		t.Fatal("inventory did not reach the board intact", refusal)
	}
}
