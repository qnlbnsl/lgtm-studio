package agents

import (
	"context"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestAgentRemovalProjection(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	machine, otherMachine := f.machine(t), f.machine(t)
	working := f.lead(t, machine, "working", true)
	stopped := f.lead(t, machine, "stopped", false)
	failed := f.lead(t, machine, "starting", true)
	f.timeoutStarting(t, failed)
	other := f.lead(t, otherMachine, "working", true)
	f.saveChoice(t, machine)
	f.saveChoice(t, otherMachine)
	f.installIntentCommand(t, f.intent(t, working, false, true))
	unknown := failed
	unknown.start = recordsID(t)
	f.installIntentCommand(t, f.intent(t, unknown, true, false))
	otherIntent := f.installIntentCommand(t, f.intent(t, other, false, true))

	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
SELECT $1, n, 1, transaction_timestamp(), n, 'agent', 'Scripted answer'
FROM generate_series(2, 300) AS n`, working.agent); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE agents SET last_item_number = 300, thread_revision = 300
WHERE id = $1`, working.agent); err != nil {
			return err
		}
		command := recordsID(t)
		_, err := tx.Exec(ctx, `
INSERT INTO agent_deferred_settlements (machine_id, command_id, agent_id, start_id, turn, kind, outcome)
VALUES ($1, $2, $3, $4, 1, 'prompt', 'done')`, machine, command, working.agent, working.start)
		return err
	})
	f.apply(t, otherMachine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO agent_deferred_settlements (machine_id, command_id, agent_id, start_id, turn, kind, outcome)
VALUES ($1, $2, $3, $4, 1, 'prompt', 'done')`, otherMachine, recordsID(t), other.agent, other.start)
		return err
	})
	f.seedRemovalFanout(t, machine, working.repository)

	hub := link.NewHub()
	state := link.NewState(f.db, f.registry, hub)
	requireRecordsWrite(t, state.RegisterPart(link.PartHooks{MachineRemoved: f.service.RemoveMachine}), "The fixture could not register Agents removal.")
	requireRecordsWrite(t, state.RegisterPart(link.PartHooks{MachineRemoved: removalProjectsRefreshDouble}), "The fixture could not register Projects removal.")

	unaffected := f.snapshot(t, other)
	stoppedThread := removalThreadPrefix(t, f, stopped, 1)
	workingThread := removalThreadPrefix(t, f, working, 300)
	failedThread := removalThreadPrefix(t, f, failed, 2)
	if got := f.count(t, machine); got != 256 {
		t.Fatal("The fixture did not begin with 256 occupied slots.")
	}
	before := recordsFeedHead(t, f.observer)
	err := f.write(t, machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		if err := f.registry.Delete(ctx, tx, machine); err != nil {
			return err
		}
		return state.Forget(ctx, tx, machine)
	})
	requireRecordsWrite(t, err, "The bounded machine removal did not commit.")

	f.requireAgentReferences(t, before, "agents//!refresh", "agent_thread//!refresh", "harness_choices//!refresh")
	if got := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM feed WHERE position > $1", before); got != 5 {
		t.Errorf("The removal wrote %d references, want 5 across the three parts.", got)
	}
	f.requireLead(t, working, "failed", working.run, 0, "machine_removed", false, false, 301)
	f.requireNote(t, working, 301, 1, 301, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)
	f.requireLead(t, stopped, "stopped", stopped.run, 0, "", false, false, 1)
	f.requireLead(t, failed, "failed", "", 0, "machine_removed", true, false, 2)
	for _, prior := range []struct {
		lead reportLead
		last int64
		text string
	}{{stopped, 1, stoppedThread}, {working, 300, workingThread}, {failed, 2, failedThread}} {
		if removalThreadPrefix(t, f, prior.lead, prior.last) != prior.text {
			t.Error("Removal changed existing conversation history.")
		}
		if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM projects p JOIN repositories r ON r.id = p.repository_id
    WHERE p.id = $1 AND p.folder_id = $2 AND p.machine_id = $3 AND p.lead_agent_id = $4 AND r.id = $5)`,
			prior.lead.project, prior.lead.folder, machine, prior.lead.agent, prior.lead.repository) {
			t.Error("Removal discarded the historical project or repository identity.")
		}
	}
	if !storetest.Scalar[bool](t, f.observer, `
SELECT (SELECT count(*) FROM agents WHERE machine_id = $1) = 257
    AND NOT EXISTS (SELECT FROM agents WHERE machine_id = $1 AND
      (holds_folder OR active_turn IS NOT NULL OR state NOT IN ('failed', 'stopped')))
    AND NOT EXISTS (SELECT FROM harness_choices WHERE machine_id = $1)
    AND NOT EXISTS (SELECT FROM agent_stop_intents WHERE machine_id = $1)
    AND NOT EXISTS (SELECT FROM agent_deferred_settlements WHERE machine_id = $1)
    AND NOT EXISTS (SELECT FROM repository_folders WHERE machine_id = $1)`, machine) {
		t.Error("Removal dropped historical leads or retained machine-scoped live work.")
	}
	if f.snapshot(t, other).rows != unaffected.rows || f.count(t, otherMachine) != 1 {
		t.Error("Removal changed another machine's working lead or occupied capacity.")
	}
	f.requireIntent(t, otherIntent, true)
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM harness_choices WHERE machine_id = $1)
    AND EXISTS (SELECT FROM agent_deferred_settlements WHERE machine_id = $1)`, otherMachine) {
		t.Error("Removal deleted another machine's choices or deferred work.")
	}
}

func (f *leadReportsFixture) seedRemovalFanout(t *testing.T, machine, repository string) {
	t.Helper()
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
WITH bulk AS (
    INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state,
        start_id, last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision,
        failure_reason, failure_before_start)
    SELECT '01000000-0000-7000-8000-' || lpad(n::text, 12, '0'),
        '02000000-0000-7000-8000-' || lpad(n::text, 12, '0'), $1, 'Scripted lead', 'claude', 4, 'failed',
        '03000000-0000-7000-8000-' || lpad(n::text, 12, '0'), 1, true, 1, 1, 1, 'start_timed_out', true
    FROM generate_series(1, 254) AS n RETURNING id
)
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
SELECT id, 1, 1, transaction_timestamp(), 1, 'user', $2 FROM bulk`, machine, initialRecordsGoal); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, held_by_agent_id)
SELECT '04000000-0000-7000-8000-' || right(id, 12), $2, $1, '/checkout/' || right(id, 12), id
FROM agents WHERE machine_id = $1 AND left(id, 8) = '01000000'`, machine, repository)
		return err
	})
}

func removalThreadPrefix(t *testing.T, f *leadReportsFixture, lead reportLead, last int64) string {
	t.Helper()
	return storetest.Scalar[string](t, f.observer, `
SELECT jsonb_agg(to_jsonb(i) ORDER BY number)::text FROM thread_items i
WHERE agent_id = $1 AND number <= $2`, lead.agent, last)
}

// removalProjectsRefreshDouble supplies the companion cleanup and refresh that Projects item 7 owns.
func removalProjectsRefreshDouble(ctx context.Context, tx *store.Tx, machine string) error {
	if _, err := tx.Exec(ctx, "DELETE FROM repository_folders WHERE machine_id = $1", machine); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "repositories", Key: "refresh", Change: store.Saved})
}

func TestRemovalDuringWorkerStart(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		worker := f.builder(t)
		var changes []WorkerChange
		f.service.RegisterWorkerChanges(func(_ context.Context, _ *store.Tx, c WorkerChange) error { changes = append(changes, c); return nil })
		f.write(t, func(ctx context.Context, tx *store.Tx) error { return ExpectWorkerStart(ctx, tx, worker, "queue") })
		for range 2 {
			f.write(t, func(ctx context.Context, tx *store.Tx) error { return f.service.RemoveMachine(ctx, tx, f.machine) })
		}
		if len(changes) != 1 || changes[0].Kind != WorkerEnded || changes[0].RequestedStart != worker.StartID || changes[0].FailureReason != "machine_removed" {
			t.Fatalf("Wrong removal notice: %v", changes)
		}
	})
}
