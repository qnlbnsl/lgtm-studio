package agents

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

var wantUIImportTools = []string{"record_ui_inventory", "capture_ui_page", "check_ui_item", "decide_ui_region", "add_ui_flow"}

func TestUIImportToolScope(t *testing.T) {
	t.Parallel()
	for tool, rules := range map[string][]string{
		"decide_ui_region": {"false_positive", "one pixel", "broken links", "reason"},
		"record_mocks":     {"two linked pages", "without a leading slash"},
		"record_design":    {"once", "both themes"},
	} {
		description := requireToolDefinition(t, tool)["description"].(string)
		for _, rule := range rules {
			if !strings.Contains(description, rule) {
				t.Errorf("%s omits %q", tool, rule)
			}
		}
	}
	if text := requireToolDefinition(t, "record_ui_inventory")["description"].(string); !strings.Contains(text, "never drawn") || !strings.Contains(text, "same source file") {
		t.Error("The inventory tool omits how to correct a route that was never drawn.")
	}
	if text := requireToolDefinition(t, "capture_ui_page")["description"].(string); !strings.Contains(text, "design/import-interface.fig") {
		t.Error("The capture tool omits the default drawing.")
	}
	req, why := toolRequest("capture_ui_page", []byte(`{"preview_id":"p","list_id":"first","states":[{"key":"k","script":{"route":"/","instances":[{"key":"m","selector":"button","overrides":[{"property":"Label","value":""}]}]}}]}`))
	if why != "" || req.GetOpenpencil().GetTool() != "capture_ui_page" || !strings.Contains(req.GetOpenpencil().ArgumentsJson, "overrides") {
		t.Fatal(why)
	}
	if _, why := toolRequest("capture_ui_page", []byte(`{"list_id":"bad","preview_id":"p","states":[{"key":"k","script":{"code":"noop"}}]}`)); why == "" {
		t.Fatal("free script accepted")
	}
	req, why = toolRequest("check_ui_item", []byte(`{"list_id":"final","states":[{"key":"k"}],"preview_id":"integrated"}`))
	if why != "" || req.GetOpenpencil().GetTool() != "check_ui_item" {
		t.Fatal(why)
	}
	if _, why := toolRequest("check_ui_item", []byte(`{"key":"k"}`)); why == "" {
		t.Fatal("old single-state input accepted")
	}
	req, why = toolRequest("add_ui_flow", []byte(`{"screen_key":"s","links":[{"instance_id":"1:5","remove":true},{"layer_name":"orders","layer_number":2,"destination_key":"paid"}]}`))
	if flow := req.GetAddUiFlow(); why != "" || len(flow.GetLinks()) != 2 || !flow.Links[0].Remove || flow.Links[1].LayerName != "orders" || flow.Links[1].LayerNumber != 2 {
		t.Fatal(why)
	}
	req, why = toolRequest("record_ui_inventory", []byte(`{"cell":"web","screens":[{"route":"/","source_path":"web/router.ts","states":["Home"]}]}`))
	if why != "" || req.GetRecordUiInventory().GetScreens()[0].SourcePath != "web/router.ts" {
		t.Fatal(why)
	}
	req, why = toolRequest("record_ui_inventory", []byte(`{"cell":"lib","nothing_to_draw":"It only exports date helpers."}`))
	if why != "" || req.GetRecordUiInventory().GetNothingToDraw() != "It only exports date helpers." {
		t.Fatal(why)
	}
	req, why = toolRequest("decide_ui_region", []byte(`{"evidence_hash":"h","verdict":"false_positive","reason":"clock"}`))
	if why != "" || req.GetDecideUiRegion().Verdict != link.UiVerdict_UI_VERDICT_FALSE_POSITIVE {
		t.Fatal(why)
	}
}

func TestUIFlowBatchSize(t *testing.T) {
	input := &link.AddUiFlowRequest{ScreenKey: strings.Repeat("a", 64)}
	for i := range 370 {
		input.Links = append(input.Links, &link.UiFlow{LayerName: fmt.Sprintf("order-%d", i), DestinationKey: strings.Repeat("b", 64)})
	}
	raw, err := json.Marshal(input)
	if err != nil || len(raw) >= 64<<10 {
		t.Fatal("batch size", len(raw), err)
	}
	req, why := toolRequest("add_ui_flow", raw)
	if why != "" || len(req.GetAddUiFlow().GetLinks()) != 370 || req.GetAddUiFlow().Links[369].LayerName != "order-369" {
		t.Fatal("incomplete list", why)
	}
}

func TestUIFlowPages(t *testing.T) {
	const page = `{"screen_key":"a","links":[{"layer_name":"Next","destination_key":"b"}]}`
	raw := `{"pages":[` + page + `,{"screen_key":"b","links":[{"instance_id":"1:2","remove":true}]}]}`
	req, why := toolRequest("add_ui_flow", []byte(raw))
	if why != "" {
		t.Fatal(why)
	}
	pages := req.GetAddUiFlow().GetPages()
	if len(pages) != 2 || pages[0].ScreenKey != "a" || pages[0].Links[0].DestinationKey != "b" || pages[1].Links[0].InstanceId != "1:2" || !pages[1].Links[0].Remove {
		t.Fatal(req)
	}
	schema := requireToolDefinition(t, "add_ui_flow")["inputSchema"].(map[string]any)
	array := schema["properties"].(map[string]any)["pages"].(map[string]any)
	if array["minItems"] != 1 || array["maxItems"] != 32 || schema["required"] != nil {
		t.Fatal(schema)
	}
	for _, invalid := range []string{`{}`, `{"pages":[]}`, `{"screen_key":"a","links":[],"pages":[` + page + `]}`, `{"pages":[` + page + `,` + page + `]}`} {
		if _, why := toolRequest("add_ui_flow", []byte(invalid)); why == "" {
			t.Fatal("accepted", invalid)
		}
	}
	linkResult := &link.UiFlowNode{SourceNodeId: "1:2", DestinationNodeId: "1:3"}
	check := func(result *link.AddUiFlowResult, want string) {
		t.Helper()
		out := toolResult(&link.CallToolResponse{Result: &link.CallToolResponse_AddUiFlow{AddUiFlow: result}})
		if out["isError"] != false || out["content"].([]map[string]string)[0]["text"] != want {
			t.Fatal(out)
		}
	}
	check(&link.AddUiFlowResult{Links: []*link.UiFlowNode{linkResult}}, `{"links":[{"destination_node_id":"1:3","source_node_id":"1:2"}]}`)
	check(&link.AddUiFlowResult{Pages: []*link.UiFlowPageResult{{ScreenKey: "a", Links: []*link.UiFlowNode{linkResult}}, {ScreenKey: "b", Refusal: "Missing."}}}, `{"pages":[{"links":[{"destination_node_id":"1:3","source_node_id":"1:2"}],"screen_key":"a"},{"refusal":"Missing.","screen_key":"b"}]}`)
}

func TestUIFlowPagesSize(t *testing.T) {
	input := &link.AddUiFlowRequest{}
	for i := range 32 {
		page := &link.UiFlowPage{ScreenKey: fmt.Sprintf("%064x", i)}
		for j := range 8 {
			page.Links = append(page.Links, &link.UiFlow{LayerName: fmt.Sprintf("order-%d", j), DestinationKey: strings.Repeat("b", 64)})
		}
		input.Pages = append(input.Pages, page)
	}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	req, why := toolRequest("add_ui_flow", raw)
	if why != "" {
		t.Fatal(why)
	}
	id := strings.Repeat("a", 36)
	req.AgentId, req.RunId, req.StartId, req.CallId = id, id, id, id
	t.Logf("32 x 8: JSON %d bytes, link %d bytes", len(raw), proto.Size(req))
	if len(raw) > 64<<10 || proto.Size(req) > 64<<10 {
		t.Fatal("too large")
	}
	input.Pages = append(input.Pages, &link.UiFlowPage{ScreenKey: "extra", Links: input.Pages[0].Links})
	raw, _ = json.Marshal(input)
	if _, why := toolRequest("add_ui_flow", raw); why == "" {
		t.Fatal("accepted 33 pages")
	}
	input.Pages = input.Pages[:32]
	input.Pages[0].Links[0].LayerName = strings.Repeat("x", 64<<10)
	raw, _ = json.Marshal(input)
	if _, why := toolRequest("add_ui_flow", raw); !strings.Contains(why, "limit") {
		t.Fatal("oversize request", why)
	}

}

func TestUIQueueControl(t *testing.T) {
	for _, raw := range []string{`{"list_id":"again","cancel":true,"agent_id":"team"}`, `{"list_queued":true,"cursor":"queue-10"}`} {
		if req, why := toolRequest("capture_ui_page", []byte(raw)); why != "" || req.GetOpenpencil() == nil {
			t.Fatal(raw, why)
		}
	}
	for _, raw := range []string{`{"list_queued":true,"offset":10}`, `{"cancel":true}`, `{"list_queued":true,"cancel":true,"list_id":"work"}`, `{"list_id":"work","agent_id":"team"}`, `{"cancel":true,"list_id":"work","states":[{"key":"k"}]}`, `{"cancel":true,"list_id":"work","preview_id":"x"}`} {
		if _, why := toolRequest("check_ui_item", []byte(raw)); why == "" {
			t.Fatal("ambiguous queue request", raw)
		}
	}
}
