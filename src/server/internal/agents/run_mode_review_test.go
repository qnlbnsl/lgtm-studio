package agents

import (
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The checks of the first review of item X4 of the interactive parity design.

// TestFirstRunModeChangeShowsOnTheWatch checks that the agents watch shows the first change of an
// ACP agent, whose writer fence is still zero, while it runs and when its stop fails.
func TestFirstRunModeChangeShowsOnTheWatch(t *testing.T) {
	f, client, acp := newInteractiveAgent(t)
	watched := func() *webv1.Agent {
		t.Helper()
		record, err := scanAgentCollectionRecord(f.observer.QueryRow(t.Context(), agentCollectionSelect+" WHERE a.id = $1", acp.agent))
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	if fence := storetest.Scalar[int64](t, f.observer, "SELECT writer_fence FROM agents WHERE id = $1", acp.agent); fence != 0 {
		t.Fatalf("The fixture's ACP agent has the writer fence %d, want 0.", fence)
	}
	if got := watched().GetRunModeChange(); got != webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_UNSPECIFIED {
		t.Fatalf("An ACP agent that never changed shows the change %v.", got)
	}
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: acp.agent, RunMode: modeInteractive}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	if got := watched().GetRunModeChange(); got != changeChanging {
		t.Fatalf("The watch shows the first change as %v, want changing.", got)
	}
	stops, ids := f.agentCommandIDs(t, acp, link.CommandStopAgent)
	if len(stops) != 1 {
		t.Fatalf("Got %d stops, want 1.", len(stops))
	}
	stop := stops[0]
	stop.Id, stop.Attempt = ids[0], 1
	settleAgentDouble(t, f.leadReportsFixture, link.Settlement{MachineID: acp.machine, Command: stop, Outcome: link.OutcomeExpired})
	record := watched()
	if record.GetRunModeChange() != changeFailed || record.GetRunModeChangeCause() != causeCloseFailed {
		t.Fatalf("The watch shows the failed first change as %v with the cause %q.", record.GetRunModeChange(), record.GetRunModeChangeCause())
	}
	if record.GetRunMode() == modeInteractive {
		t.Fatal("The watch shows the agent in the mode that it failed to reach.")
	}
}
