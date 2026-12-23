package agents

import (
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestReadActionRunToolArgumentsAndApproval(t *testing.T) {
	t.Parallel()
	for _, set := range []linkv1.AgentToolSet{
		linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD,
		linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER,
		linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY,
	} {
		if !slices.ContainsFunc(toolsOfSet(set), func(tool map[string]any) bool { return tool["name"] == "read_action_run" }) {
			t.Errorf("The set %s does not list read_action_run.", set)
		}
	}
	const name = "read_action_run"
	for _, bad := range []string{
		`{}`, `{"run_id":"run","step":0}`, `{"run_id":"run","offset":0}`,
		`{"run_id":"run","job":0,"step":-1}`, `{"run_id":"run","project_id":"other"}`,
	} {
		if request, refusal := toolRequest(name, []byte(bad)); request != nil || refusal == "" {
			t.Errorf("The tool accepted %s.", bad)
		}
	}
	request, refusal := toolRequest(name, []byte(`{"run_id":"run","job":0,"step":0,"offset":8}`))
	if request == nil || refusal != "" {
		t.Fatalf("A bounded log read returned %v, %q.", request, refusal)
	}
	message := request.ProtoReflect()
	arm := message.WhichOneof(message.Descriptor().Oneofs().ByName("tool"))
	if parsed := toolValue(message.Get(arm).Message()); parsed["job"] != uint32(0) || parsed["step"] != uint32(0) || parsed["offset"] != uint64(8) {
		t.Errorf("The tool relayed %v.", parsed)
	}
	codex := codexCalls{open: map[string]string{"read": name}}
	if !codex.approves(acpPermission{callID: "read", mcpApproval: true}, workerToolNames) {
		t.Error("Codex refused the tool.")
	}
}
