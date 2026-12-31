package agents

import (
	"encoding/json"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestOpenPencilToolUsesOnlyLeadToolSets(t *testing.T) {
	t.Parallel()
	for _, set := range []linkv1.AgentToolSet{
		linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD, linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY,
		linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER,
	} {
		listed := false
		for _, tool := range toolsOfSet(set) {
			listed = listed || tool["name"] == "openpencil"
		}
		if listed != (set != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER) {
			t.Errorf("The %s tool set lists OpenPencil: %t.", set, listed)
		}
	}
	request, refusal := toolRequest("openpencil", json.RawMessage(
		`{"operation":"call","tool":"list_pages","arguments_json":"{}"}`))
	if refusal != "" || !strings.Contains(request.String(), "list_pages") {
		t.Fatalf("The openpencil call became %v with refusal %q.", request, refusal)
	}
}

func TestRecordDesignExplainsExistingArchiveImport(t *testing.T) {
	t.Parallel()
	schema := requireToolDefinition(t, "record_design")
	description, _ := schema["description"].(string)
	for _, part := range []string{"existing", ".fig", "flows", "generated tokens"} {
		if !strings.Contains(description, part) {
			t.Errorf("The record_design description omits %q.", part)
		}
	}
}

func TestOpenPencilSave(t *testing.T) {
	t.Parallel()
	schema, err := json.Marshal(requireToolDefinition(t, "openpencil"))
	if err != nil || !strings.Contains(string(schema), `"save"`) || !strings.Contains(string(schema), "before committing") {
		t.Fatal(string(schema), err)
	}
	req, why := toolRequest("openpencil", json.RawMessage(`{"operation":"save"}`))
	if why != "" || req.GetOpenpencil().GetOperation() != "save" {
		t.Fatal(req, why)
	}
	for _, saved := range []bool{false, true} {
		answer := &linkv1.OpenPencilResult{Saved: saved, Sha256: "digest"}
		if !saved {
			answer.ResultJson = "{}"
		}
		result := toolResult(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Openpencil{Openpencil: answer}})
		content := result["content"].([]map[string]string)
		var reply map[string]any
		if json.Unmarshal([]byte(content[0]["text"]), &reply) != nil || reply["saved"] != saved || reply["sha256"] != "digest" || (reply["result"] == nil) != saved {
			t.Fatal(result)
		}
	}
}
