package agents

import (
	"context"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestTurnOpenedHearsEachTurn covers finding M2 of review s1-conform-account-usage. The hook of
// opened turns hears the opening turn of an accepted start, a message that opens a turn of an idle
// agent, and a waiting message that becomes the next turn, each with the agent's start.
func TestTurnOpenedHearsEachTurn(t *testing.T) {
	t.Parallel()
	f := newSteerFixture(t)
	var heard []int64
	lead := f.lead(t, f.connected, "starting", true)
	f.service.SetTurnOpened(func(_ context.Context, _ *store.Tx, agentID, startID string, turn int64) error {
		if agentID != lead.agent || startID != lead.start {
			t.Errorf("A turn was reported for agent %s and start %s.", agentID, startID)
		}
		heard = append(heard, turn)
		return nil
	})
	run := recordsID(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, lead.started(run))
	})
	lead.run = run
	if !slices.Equal(heard, []int64{1}) {
		t.Fatalf("The accepted start reported the turns %v, want its opening turn 1.", heard)
	}
	f.turnEnd(t, lead, run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.send(t, lead, "Start the work.", 2, 2)
	f.send(t, lead, "A follow-up.", 2, 3)
	f.turnEnd(t, lead, run, 2, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if !slices.Equal(heard, []int64{1, 2, 3}) {
		t.Fatalf("The turns reported were %v, want 1, 2 and 3.", heard)
	}
}
