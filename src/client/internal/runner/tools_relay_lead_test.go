package runner

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The lead's tools reach the link over the runner's socket. Each is offered to a lead,
// so the relay must pass it on instead of refusing it before the server sees it.
func TestLeadToolsRelayOverRunnerSocket(t *testing.T) {
	const agent, start, run = "agent-lead", "start-lead", "run-lead"
	caller := &fakeToolCaller{replies: []*linkv1.CallToolResponse{
		{Result: &linkv1.CallToolResponse_ProposeModels{ProposeModels: &linkv1.ProposeModelsResult{}}},
		{Result: &linkv1.CallToolResponse_AskOwner{AskOwner: &linkv1.AskOwnerResult{RequestId: "request-7"}}},
		{Result: &linkv1.CallToolResponse_ReadPromotedChat{ReadPromotedChat: &linkv1.ReadPromotedChatResult{}}},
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
	l.toolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD
	r.mu.Lock()
	r.leads[start] = l
	r.mu.Unlock()
	server, err := r.grantTools(l)
	if err != nil {
		t.Fatal(err)
	}

	tool := startFixtureTool(t, server)
	_, failure, reply := listAndCall(t, tool, "propose_models", map[string]any{
		"harness": "claude", "role": "builder", "complexity": "medium", "model_id": "standard", "effort_id": "high",
	})
	if failure != "" || reply != `{"proposed":true}` {
		t.Fatalf("propose_models returned %q with list error %q.", reply, failure)
	}
	_, failure, reply = listAndCall(t, tool, "ask_owner", map[string]any{"question": "Go on?"})
	if failure != "" || reply != `{"request_id":"request-7"}` {
		t.Fatalf("ask_owner returned %q with list error %q.", reply, failure)
	}
	_, failure, reply = listAndCall(t, tool, "read_promoted_chat", map[string]any{"before": "17"})
	if failure != "" || reply != `{"messages":[]}` {
		t.Fatalf("read_promoted_chat returned %q with list error %q.", reply, failure)
	}

	calls := caller.recorded()
	if len(calls) != 3 {
		t.Fatalf("The link received %d calls, want three.", len(calls))
	}
	for _, call := range calls {
		if call.GetAgentId() != agent || call.GetStartId() != start || call.GetRunId() != run {
			t.Fatalf("A call reached the link as %v.", call)
		}
	}
	propose := calls[0].GetProposeModels()
	if propose.GetHarness() != "claude" || propose.GetRole() != "builder" || propose.GetComplexity() != "medium" ||
		propose.GetModelId() != "standard" || propose.GetEffortId() != "high" {
		t.Fatalf("propose_models reached the link as %v.", calls[0])
	}
	if calls[1].GetAskOwner().GetQuestion() != "Go on?" {
		t.Fatalf("ask_owner reached the link as %v.", calls[1])
	}
	if calls[2].GetReadPromotedChat().GetBefore() != "17" {
		t.Fatalf("read_promoted_chat reached the link as %v.", calls[2])
	}
}
