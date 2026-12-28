package agents

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

var wantUIImportTools = []string{"record_ui_inventory", "capture_ui_page", "check_ui_item", "decide_ui_region", "add_ui_flow"}

func TestUIImportToolScope(t *testing.T) {
	t.Parallel()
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
