package agents

import (
	"context"
	"errors"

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
	Releasing   bool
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
	if err := s.queueApprovedStops(ctx, tx, machineID); err != nil {
		return err
	}
	if err := s.resumeClosedChanges(ctx, tx, machineID); err != nil {
		return err
	}
	// The stream has caught up: a dialog that still waits counts again (issue 1931).
	if err := s.confirmCaughtUpDialogs(ctx, tx, machineID); err != nil {
		return err
	}
	// Every report of the runner's recovery has applied before its inventory, so each agent that a
	// restart of the machine or a new runner program ended is marked by now. The start gate opens
	// in this write, and the marked agents resume in it.
	if err := s.resumeMarkedAgents(ctx, tx, machineID); err != nil {
		return err
	}
	return s.advanceHarnessRestarts(ctx, tx, machineID, "", true)
}

// reconcileAgentStarts settles the recorded starts of the machine against its fresh inventory. A
// kept and living start of a working or idle agent, reported with the run of the current stream,
// is adopted: that run becomes the agent's run, and its state, active turn and waiting messages
// stay. The notices that waited while the agent belonged to the older run are then sent. A living
// start that is reported with the run that the agent already has stays as it is, because the
// runner reports its end. A start of that run whose processes are gone also stays while a stop of it
// waits, because the report of its end follows the inventory. Every other working or idle agent fails with "process not reported".
func (s *Service) reconcileAgentStarts(ctx context.Context, tx *store.Tx, machineID string, starts []*linkv1.HeldAgentStart) error {
	currentRun, err := machineCurrentRun(ctx, tx, machineID)
	if err != nil {
		return err
	}
	reported := make(map[stopTarget]*linkv1.HeldAgentStart, len(starts))
	for _, start := range starts {
		reported[stopTarget{AgentID: start.GetAgentId(), StartID: start.GetStartId()}] = start
	}

	rows, err := tx.Query(ctx, `
SELECT id, start_id, state, run_id, active_turn, holds_folder, coalesce(idle_release = 'releasing', false)
FROM agents
WHERE machine_id = $1 AND start_id IS NOT NULL AND NOT writer_closed
    AND idle_release IS DISTINCT FROM 'released' AND (holds_folder OR state IN ('working', 'idle'))
ORDER BY id`, machineID)
	if err != nil {
		return err
	}
	leads, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (inventoryLead, error) {
		var lead inventoryLead
		err := row.Scan(&lead.AgentID, &lead.StartID, &lead.State, &lead.RunID, &lead.ActiveTurn, &lead.HoldsFolder, &lead.Releasing)
		return lead, err
	})
	if err != nil {
		return err
	}

	requestedAt, err := stopRequestTime(ctx, tx)
	if err != nil {
		return err
	}
	var adopted []string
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
			if start.GetKept() && start.GetProcessAlive() && currentRun != "" && start.GetRunId() == currentRun {
				if _, err := tx.Exec(ctx, "UPDATE agents SET run_id = $2 WHERE id = $1", lead.AgentID, currentRun); err != nil {
					return err
				}
				// The keeper continues the same items under the new runner's run.
				// Include late output from earlier turns of this start.
				if _, err := tx.Exec(ctx, `
UPDATE thread_output_items SET run_id = $4
WHERE agent_id = $1 AND start_id = $2 AND run_id = $3`, lead.AgentID, lead.StartID, lead.RunID, currentRun); err != nil {
					return err
				}
				// The requests that the keeper still holds stay open, and the start's other ones close.
				if err := s.keepAdoptedRequests(ctx, tx, lead.AgentID, lead.StartID, start.GetOpenRequests()); err != nil {
					return err
				}
				adopted = append(adopted, lead.AgentID)
				continue
			}
			if start != nil && lead.RunID != nil && *lead.RunID == start.GetRunId() {
				// The runner still holds the start and carries out its stop. Its report of the end
				// follows this inventory and says how the agent ended.
				if stopping, err := Stopping(ctx, tx, machineID, lead.AgentID, lead.StartID); err != nil {
					return err
				} else if stopping {
					continue
				}
			}
			if lead.Releasing {
				// The process is gone, and the stop that the sweep sends again brings the report of its end.
				if _, err := tx.Exec(ctx, "UPDATE agents SET idle_stop_id = NULL WHERE id = $1", lead.AgentID); err != nil {
					return err
				}
				continue
			}
			var note webv1.ThreadNoteKind
			var turn int64
			if lead.ActiveTurn != nil {
				note, turn = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED, *lead.ActiveTurn
			}
			// A start of an older run of the runner ended with that run, so its open requests
			// close as "runner restarted" before the failure closes the rest as "agent ended".
			if currentRun != "" && (lead.RunID == nil || *lead.RunID != currentRun) {
				if err := s.requestStartEnded(ctx, tx, lead.AgentID, lead.StartID, "runner_restarted"); err != nil {
					return err
				}
			}
			c, err := readModeState(ctx, tx, lead.AgentID)
			if err != nil {
				return err
			}
			if c.changing() {
				intent, err := readStopIntent(ctx, tx, machineID, lead.AgentID, lead.StartID)
				if err != nil {
					return err
				}
				if intent == nil && lead.HoldsFolder {
					// Inventory lost the writer. The change requires its exact cleanup report, which
					// opens the next start or fails the change.
					if err := s.stopForChange(ctx, tx, machineID, lead.AgentID, lead.StartID, c); err != nil {
						return err
					}
					continue
				}
			}
			if err := s.finishLeadState(ctx, tx, lead.AgentID, "failed", "process_not_reported", false, lead.HoldsFolder, turn, note, ""); err != nil {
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

	// Every lead of the machine is settled now, so a notice finds its lead adopted or final.
	for _, agentID := range adopted {
		if err := s.sendWaitingNotices(ctx, tx, machineID, agentID); err != nil {
			return err
		}
	}
	return nil
}

// machineCurrentRun returns the run of the machine's current stream, or an empty text when the
// machine never connected. A restarted runner's new process is the current run from its
// admission on, before its inventory adopts the kept starts of the older run.
func machineCurrentRun(ctx context.Context, tx *store.Tx, machineID string) (string, error) {
	var run *string
	err := tx.QueryRow(ctx, "SELECT admitted_run_id FROM link_machines WHERE machine_id = $1", machineID).Scan(&run)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil || run == nil {
		return "", err
	}
	return *run, nil
}

// AllowAgentStart supplies the Agents readiness check in Link's machine-locked write.
func (s *Service) AllowAgentStart(ctx context.Context, tx *store.Tx, machineID string) (bool, error) {
	var ready bool
	err := tx.QueryRow(ctx, `SELECT NOT EXISTS (
SELECT 1 FROM agent_stop_intents WHERE machine_id = $1 AND unknown_start
)`, machineID).Scan(&ready)
	return ready, err
}
