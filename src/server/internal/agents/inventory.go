package agents

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type inventoryLead struct {
	stopTarget
	State       string
	RunID       *string
	ActiveTurn  *int64
	HoldsFolder bool
}

// AgentStartsApplied reconciles fresh inventory under the machine lock, after replay and run promotion.
func (s *Service) AgentStartsApplied(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStarts) error {
	if err := s.reconcileAgentStarts(ctx, tx, machineID, report.GetStarts()); err != nil {
		return err
	}
	if err := s.applyDeferredSettlements(ctx, tx, machineID); err != nil {
		return err
	}
	// The inventory opens the start gate, which the agents watch shows as can_resume.
	if err := recordMachineFinalLeads(ctx, tx, machineID); err != nil {
		return err
	}
	return s.queueApprovedStops(ctx, tx, machineID)
}

func (s *Service) reconcileAgentStarts(ctx context.Context, tx *store.Tx, machineID string, starts []*linkv1.HeldAgentStart) error {
	reported := make(map[stopTarget]*linkv1.HeldAgentStart, len(starts))
	for _, start := range starts {
		reported[stopTarget{AgentID: start.GetAgentId(), StartID: start.GetStartId()}] = start
	}

	rows, err := tx.Query(ctx, `
SELECT id, start_id, state, run_id, active_turn, holds_folder
FROM agents
WHERE machine_id = $1 AND start_id IS NOT NULL
    AND (holds_folder OR state IN ('working', 'idle'))
ORDER BY id`, machineID)
	if err != nil {
		return err
	}
	leads, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (inventoryLead, error) {
		var lead inventoryLead
		err := row.Scan(&lead.AgentID, &lead.StartID, &lead.State, &lead.RunID, &lead.ActiveTurn, &lead.HoldsFolder)
		return lead, err
	})
	if err != nil {
		return err
	}

	requestedAt := time.Now()
	for _, lead := range leads {
		start := reported[lead.stopTarget]
		if lead.HoldsFolder {
			delete(reported, lead.stopTarget)
		}

		switch lead.State {
		case "working", "idle":
			if start.GetProcessAlive() && lead.RunID != nil && *lead.RunID == start.GetRunId() {
				continue
			}
			var note webv1.ThreadNoteKind
			var turn int64
			if lead.ActiveTurn != nil {
				note, turn = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED, *lead.ActiveTurn
			}
			if err := s.finishLeadState(ctx, tx, lead.AgentID, "failed", "process_not_reported", false, lead.HoldsFolder, turn, note); err != nil {
				return err
			}
		case "failed", "stopped":
			// The final state already has priority over inventory.
		default:
			// A starting lead is decided by a report, settlement or deadline.
			continue
		}

		if lead.HoldsFolder {
			if err := s.putStopIntent(ctx, tx, machineID, lead.AgentID, lead.StartID, false, nil, requestedAt); err != nil {
				return err
			}
		}
	}

	// Unmatched and previously released pairs get their own exact cleanup intents.
	for _, start := range starts {
		target := stopTarget{AgentID: start.GetAgentId(), StartID: start.GetStartId()}
		if _, unmatched := reported[target]; unmatched {
			if err := s.putStopIntent(ctx, tx, machineID, target.AgentID, target.StartID, true, nil, requestedAt); err != nil {
				return err
			}
		}
	}
	return nil
}

// AllowAgentStart supplies the Agents readiness check in Link's machine-locked write.
func (s *Service) AllowAgentStart(ctx context.Context, tx *store.Tx, machineID string) (bool, error) {
	var ready bool
	err := tx.QueryRow(ctx, `SELECT NOT EXISTS (
SELECT 1 FROM agent_stop_intents WHERE machine_id = $1 AND unknown_start
)`, machineID).Scan(&ready)
	return ready, err
}
