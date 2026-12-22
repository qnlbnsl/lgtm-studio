package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestContextUse covers the reading of an agent's context window. A report of the producing run
// replaces the stored reading, and a replayed report with an older event number, a report of
// another run and an invalid reading change nothing. A start that opens a new session clears the
// reading, and a resume of the saved session keeps it.
func TestContextUse(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	observe := func(number uint64, run string, used, window uint64) {
		t.Helper()
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyContextObserved(ctx, tx, lead.machine, &linkv1.Event{
				Number: number,
				Report: &linkv1.Event_ContextObserved{ContextObserved: &linkv1.ContextObserved{
					AgentId: lead.agent, StartId: lead.start, RunId: run, UsedTokens: used, WindowTokens: window,
				}},
			})
		})
	}

	f.requireContext(t, lead.agent, -1, -1)
	observe(10, lead.run, 50_000, 200_000)
	f.requireContext(t, lead.agent, 50_000, 200_000)
	observe(9, lead.run, 10_000, 200_000)
	observe(11, recordsID(t), 10_000, 200_000)
	observe(12, lead.run, 10_000, 0)
	observe(13, lead.run, 10_000_001, 200_000)
	f.requireContext(t, lead.agent, 50_000, 200_000)
	observe(14, lead.run, 170_000, 200_000)
	f.requireContext(t, lead.agent, 170_000, 200_000)

	// A start's report clears the reading only when the start opened another session.
	for _, test := range []struct {
		session string
		kept    bool
	}{{"other-session", false}, {"scripted-session", true}} {
		starting := f.lead(t, f.connected, "starting", true)
		f.apply(t, starting.machine, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `
UPDATE agents SET session_id = $2, context_used_tokens = 1000, context_window_tokens = 2000,
    context_observed_at = transaction_timestamp(), context_event_number = 5
WHERE id = $1`, starting.agent, test.session)
			return err
		})
		f.apply(t, starting.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, starting.machine, starting.started(recordsID(t)))
		})
		if test.kept {
			f.requireContext(t, starting.agent, 1000, 2000)
		} else {
			f.requireContext(t, starting.agent, -1, -1)
		}
	}
}

// requireContext checks the stored reading of the agent's context. -1 means no reading.
func (f *actionsFixture) requireContext(t *testing.T, agentID string, used, window int64) {
	t.Helper()
	gotUsed := storetest.Scalar[int64](t, f.observer, "SELECT coalesce(context_used_tokens, -1) FROM agents WHERE id = $1", agentID)
	gotWindow := storetest.Scalar[int64](t, f.observer, "SELECT coalesce(context_window_tokens, -1) FROM agents WHERE id = $1", agentID)
	if gotUsed != used || gotWindow != window {
		t.Errorf("The agent's context reading is %d of %d tokens, want %d of %d.", gotUsed, gotWindow, used, window)
	}
	if used >= 0 && !storetest.Scalar[bool](t, f.observer, "SELECT context_observed_at IS NOT NULL FROM agents WHERE id = $1", agentID) {
		t.Error("The agent's context reading has no time.")
	}
}
