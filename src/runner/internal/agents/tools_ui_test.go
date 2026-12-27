package agents

import (
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"slices"
	"strings"
	"testing"
)

var wantUIImportTools = []string{"record_ui_inventory", "capture_ui_page", "check_ui_item", "decide_ui_region", "add_ui_flow"}

func TestUIImportToolScope(t *testing.T) {
	if text := requireToolDefinition(t, "capture_ui_page")["description"].(string); !strings.Contains(text, "design/import-interface.fig") {
		t.Error("The capture tool omits the default drawing.")
	}
	for _, s := range []testScope{{toolSet: link.AgentToolSet_AGENT_TOOL_SET_LEAD, importLead: true}, {toolSet: link.AgentToolSet_AGENT_TOOL_SET_LEAD, teamLead: true, importLead: true}, {toolSet: link.AgentToolSet_AGENT_TOOL_SET_LEAD}, {toolSet: link.AgentToolSet_AGENT_TOOL_SET_WORKER, importWorker: true}, {toolSet: link.AgentToolSet_AGENT_TOOL_SET_REPOSITORY}} {
		for _, name := range wantUIImportTools {
			if slices.Contains(s.names(), name) != s.importLead {
				t.Error(name, s)
			}
		}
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
	req, why = toolRequest("add_ui_flow", []byte(`{"screen_key":"s","instance_id":"1:5","remove":true}`))
	if why != "" || !req.GetAddUiFlow().GetRemove() {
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
