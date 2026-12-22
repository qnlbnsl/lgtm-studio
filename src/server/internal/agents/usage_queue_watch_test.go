package agents

import (
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestAgentWatchReportsMessagesHeldForUsage(t *testing.T) {
	t.Parallel()
	f := newSteerFixture(t)
	lead := f.idleLead(t, f.connected)
	slot := holdAccount(t, f.actionsFixture, lead)
	agentRecord := func() *webv1.Agent {
		t.Helper()
		record, err := scanAgentCollectionRecord(f.observer.QueryRow(t.Context(), agentCollectionSelect+" WHERE a.id = $1", lead.agent))
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	agentSaves := func() int {
		t.Helper()
		return storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM feed WHERE topic = 'agents' AND key = $1 AND change = 'saved'", lead.agent)
	}
	if agentRecord().GetHasUsageHeldMessages() {
		t.Fatal("An idle lead with an empty queue must have no messages held for usage.")
	}
	before := agentSaves()
	sendOwnerMessage(t, f.actionsFixture, lead, "A message waiting for usage.")
	if record := agentRecord(); !record.GetHasUsageHeldMessages() || record.GetState() != webv1.AgentState_AGENT_STATE_IDLE || record.ActiveTurn != nil {
		t.Fatal("The agent record must advertise the usage queue while the lead is idle and has no active turn.")
	}
	if agentSaves() != before+1 {
		t.Fatal("Queueing while idle must publish the agent record in the same write as the held message.")
	}
	resetHold(t, f.actionsFixture, lead, slot)
	sweepNow(t, f.actionsFixture)
	if record := agentRecord(); record.GetHasUsageHeldMessages() || record.GetActiveTurn() == 0 {
		t.Fatal("The agent record must clear the idle usage queue when the queued message starts.")
	}
}
