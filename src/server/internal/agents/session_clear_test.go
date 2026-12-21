package agents

import (
	"context"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestInteractiveSessionReportUpdatesResumeSession(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	machine := f.machine(t)
	lead := f.lead(t, machine, "starting", true)
	report := lead.started(recordsID(t))
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, machine, report)
	})
	storetest.Exec(t, f.observer, `UPDATE agents SET start_mode = $2, context_used_tokens = 200,
context_window_tokens = 1000, context_observed_at = transaction_timestamp(), context_event_number = 1 WHERE id = $1`, lead.agent, modeInteractive)
	run, session := report.RunId, report.SessionId
	report.RunId = recordsID(t)
	report.SessionId = "0b0c1a52-7a43-4c57-9d0e-3f4c5f1f2a77"
	apply := func() {
		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, machine, report)
		})
	}
	apply()
	if got := storetest.Scalar[string](t, f.observer, `SELECT session_id FROM agents WHERE id = $1`, lead.agent); got != session {
		t.Fatalf("Another run replaced the resume session with %q.", got)
	}
	report.RunId = run
	apply()
	apply()
	if !storetest.Scalar[bool](t, f.observer, `SELECT EXISTS (SELECT FROM agents WHERE id = $1 AND session_id = $2
AND run_id = $3 AND state = 'working' AND active_turn = 1 AND context_used_tokens IS NULL)`, lead.agent, report.SessionId, run) {
		t.Fatal("The interactive writer's new session was not saved with its existing turn and cleared context.")
	}
}
