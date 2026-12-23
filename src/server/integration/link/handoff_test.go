package linktest

import (
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// A clean exit reads its evidence from the record of the agent. The agent saves its handoff through
// the tool of its runner, and its next turn makes that handoff outdated.
func TestHandoffThroughTheRunner(t *testing.T) {
	t.Parallel()
	f := newPartThreeAFixture(t)
	save := func(result string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: "save_handoff", Result: result, Arguments: map[string]any{"text": "The parser works. Tests remain."}})
	}
	f.plan7 = func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{
			{save("unasked"), sevenText("the first turn ended")},
			{save("saved"), sevenText("the handoff is saved")},
			{sevenText("the lead woke and saved nothing")},
		}
		return config
	}
	lead, start, _ := f.createLead(t, "handoff goal")
	if !f.called(t, start, "unasked").refused() {
		t.Fatal("The server saved a handoff that nobody requested.")
	}
	state := func(turn string, want webv1.HandoffState) string {
		t.Helper()
		var id string
		waitFor(t, 20*time.Second, "the handoff after "+turn, func() bool {
			for _, agent := range f.agentsWhere(func(agent *webv1.Agent) bool { return agent.GetId() == lead }) {
				id = agent.GetHandoff().GetRequestId()
				return agent.GetState() == webv1.AgentState_AGENT_STATE_IDLE && agent.GetHandoff().GetState() == want
			}
			return false
		})
		return id
	}
	state("the first turn", webv1.HandoffState_HANDOFF_STATE_UNSPECIFIED)
	ask := connect.NewRequest(&webv1.RequestHandoffRequest{AgentId: lead})
	ask.Header().Set("Lgtm-Request-Key", newPairedID())
	reply, err := f.agents.RequestHandoff(t.Context(), ask)
	if err != nil {
		t.Fatal(err)
	}
	f.succeeded(t, start, "saved")
	if id := state("the request", webv1.HandoffState_HANDOFF_STATE_SAVED); id != reply.Msg.GetRequestId() {
		t.Fatalf("The saved handoff answers the request %s, want %s.", id, reply.Msg.GetRequestId())
	}
	wake := connect.NewRequest(&webv1.SendMessageRequest{AgentId: lead, Text: "A worker finished."})
	wake.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.agents.SendMessage(t.Context(), wake); err != nil {
		t.Fatal(err)
	}
	state("the later turn", webv1.HandoffState_HANDOFF_STATE_OUTDATED)
}
