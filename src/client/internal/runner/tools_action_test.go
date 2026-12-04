package runner

import (
	"context"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestRunActionRelaysOverRunnerSocket(t *testing.T) {
	const agent, start, run = "agent-worker", "start-worker", "run-client"
	const path = ".github/workflows/check.yml"
	const commit = "1234567890abcdef1234567890abcdef12345678"
	const actionRunID = "0190a000-0000-7000-8000-000000000001"
	for _, set := range []linkv1.AgentToolSet{
		linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD,
		linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER,
		linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY,
	} {
		if !slices.ContainsFunc(toolsOfSet(set), func(tool map[string]any) bool { return tool["name"] == "run_action" }) {
			t.Errorf("The set %s does not list run_action.", set)
		}
	}
	caller := &fakeToolCaller{replies: []*linkv1.CallToolResponse{
		{Result: &linkv1.CallToolResponse_RunAction{RunAction: &linkv1.RunActionResult{RunId: actionRunID}}},
	}}
	r, err := New(t.Context(), Options{
		StateDir: t.TempDir(), RunID: run, Limit: 1, Tools: caller,
		toolsSocket: shortRunnerSocket(t),
		Emit:        func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.stop()
		r.workers.Wait()
	})
	l := newLead(agent, start, run)
	l.toolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER
	r.mu.Lock()
	r.leads[start] = l
	r.mu.Unlock()
	server, err := r.grantTools(l)
	if err != nil {
		t.Fatal(err)
	}
	tool := startFixtureTool(t, server)
	_, failure, reply := listAndCall(t, tool, "run_action", map[string]any{"path": path, "commit": commit})
	if failure != "" || reply != `{"run_id":"`+actionRunID+`","state":"queued"}` {
		t.Fatalf("run_action returned %q with list error %q.", reply, failure)
	}
	calls := caller.recorded()
	if len(calls) != 1 {
		t.Fatalf("The link received %d calls, want one.", len(calls))
	}
	call := calls[0]
	if call.GetAgentId() != agent || call.GetStartId() != start || call.GetRunId() != run ||
		call.GetRunAction().GetPath() != path || call.GetRunAction().GetCommit() != commit {
		t.Fatalf("run_action reached the link as %v.", call)
	}
	for _, arguments := range []string{`{"path":".github/workflows/check.yml"}`, `{"commit":"` + commit + `"}`} {
		if request, refusal := toolRequest("run_action", []byte(arguments)); refusal == "" || request != nil {
			t.Errorf("run_action accepted incomplete arguments %s.", arguments)
		}
	}
	codex := codexCalls{open: map[string]string{"action": "run_action"}}
	if !codex.approves(acpPermission{callID: "action", mcpApproval: true}) {
		t.Fatal("Codex refused run_action.")
	}
}
