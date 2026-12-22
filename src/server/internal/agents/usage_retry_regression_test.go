package agents

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestUsageRetryBudgetRequiresAnEndedTurn(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	installStallWatch(t, f, mockStallWatch(func(w *webv1.StallWatch) { w.UsageWaitMinutes, w.UsageTries = 5, 1 }))
	lead := f.leadReport
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	f.sweepAt(t, now.Add(6*time.Minute))
	retry := int64(f.record(t, lead.agent).GetActiveTurn())
	if retry <= 1 {
		t.Fatal("The wait did not start the one permitted retry.")
	}
	hasRetry := func() bool {
		return storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_usage_waits WHERE agent_id = $1 AND tries = 1 AND NOT given_up)`, lead.agent)
	}
	if !hasRetry() {
		t.Fatal("The retry did not consume its allowance.")
	}

	// Exercise a sweep while the retry is the latest turn, but there is no report that it ended.
	sweepAt := now.Add(7 * time.Minute)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE agents SET state = 'idle', active_turn = NULL WHERE id = $1", lead.agent); err != nil {
			return err
		}
		return f.service.watchUsageLimits(ctx, tx, machines.Machine{ID: lead.machine}, sweepAt, stallRules{usageWait: 5 * time.Minute, usageTries: 1})
	})
	if !hasRetry() {
		t.Error("The sweep cleared the retry allowance before the turn ended.")
	}

	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET state = 'working', active_turn = $2 WHERE id = $1", lead.agent, retry)
		return err
	})
	f.turnEnd(t, lead, lead.run, uint64(retry), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if hasRetry() {
		t.Error("A completed turn without a usage limit did not reset the allowance.")
	}
}
