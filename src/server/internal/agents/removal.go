package agents

import (
	"context"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/terminals"
)

// RemoveMachine clears the machine's live work while preserving its leads and threads.
func (s *Service) RemoveMachine(ctx context.Context, tx *store.Tx, machineID string) error {
	if s.Workflows != nil {
		if err := s.Workflows.MachineRemoved(ctx, tx, machineID); err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, `
SELECT id, active_turn, terminal_id FROM agents a WHERE machine_id = $1 AND (
    active_turn IS NOT NULL OR terminal_id IS NOT NULL OR handoff_mode IS NOT NULL
    OR EXISTS (SELECT FROM agent_waiting_messages w WHERE w.agent_id = a.id)
) ORDER BY id`, machineID)
	if err != nil {
		return err
	}
	type activeLead struct {
		ID         string
		Turn       *int64
		TerminalID *string
	}
	active, err := pgx.CollectRows(rows, pgx.RowToStructByPos[activeLead])
	if err != nil {
		return err
	}
	for _, lead := range active {
		if err := withholdWaiting(ctx, tx, lead.ID, undeliveredRemoved, "true"); err != nil {
			return err
		}
		if lead.Turn != nil {
			if err := appendLeadNote(ctx, tx, lead.ID, *lead.Turn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED, true); err != nil {
				return err
			}
		}
		if lead.TerminalID != nil {
			if err := terminals.EndAgent(ctx, tx, *lead.TerminalID, lead.ID, true); err != nil {
				return err
			}
		}
	}
	changed, err := tx.Exec(ctx, `
UPDATE agents SET state = CASE WHEN state = 'stopped' THEN state ELSE 'failed' END, `+clearTerminalDialog+`,
    failure_reason = CASE WHEN state <> 'stopped' THEN 'machine_removed' END,
    failure_before_start = CASE
        WHEN state IN ('failed', 'stopped') THEN failure_before_start
        ELSE run_id IS NULL
    END,
    active_turn = NULL, holds_folder = false, resume_mark = NULL, state_thread_revision = thread_revision,
    run_mode_change = CASE WHEN run_mode_change = 2 THEN 1 ELSE run_mode_change END,
    handoff_mode = NULL, handoff_stop_id = NULL,
    handoff_closing = false, handoff_replacement = false
WHERE machine_id = $1 AND (holds_folder OR
    (state <> 'stopped' AND (state <> 'failed' OR failure_reason IS DISTINCT FROM 'machine_removed')))`, machineID)
	if err != nil {
		return err
	}
	if changed.RowsAffected() != 0 {
		if err := recordLeadReference(tx, true, "agents", "", ""); err != nil {
			return err
		}
	}

	// The bulk update leaves start_id intact. Complete each outstanding
	// request once, including those whose caller runs on another machine.
	pending, err := tx.Query(ctx, `SELECT a.id,a.last_turn FROM agents a JOIN agent_worker_starts s
 ON s.agent_id=a.id AND s.start_id=a.start_id WHERE a.machine_id=$1 ORDER BY a.id`, machineID)
	if err != nil {
		return err
	}
	type lostStart struct {
		ID   string
		Turn int64
	}
	lost, err := pgx.CollectRows(pending, pgx.RowToStructByPos[lostStart])
	if err != nil {
		return err
	}
	for _, w := range lost {
		if err := s.workerChanged(ctx, tx, w.ID, WorkerChange{Kind: WorkerEnded, State: "failed", FailureReason: "machine_removed", Turn: w.Turn}); err != nil {
			return err
		}
	}
	choices, err := tx.Exec(ctx, "DELETE FROM harness_choices WHERE machine_id = $1", machineID)
	if err != nil {
		return err
	}
	if choices.RowsAffected() != 0 {
		if err := recordLeadReference(tx, true, "harness_choices", "", ""); err != nil {
			return err
		}
		// Without a description no lead of the machine can be resumed.
		if err := recordLeadReference(tx, true, "agents", "", ""); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM agent_stop_intents WHERE machine_id = $1", machineID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "DELETE FROM agent_deferred_settlements WHERE machine_id = $1", machineID); err != nil {
		return err
	}
	if s.Closings != nil {
		if err := s.Closings.MachineRemoved(ctx, tx, machineID); err != nil {
			return err
		}
	}
	return s.placesGone(ctx, tx, machineID)
}
