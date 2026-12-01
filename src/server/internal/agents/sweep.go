package agents

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	agentSweepInterval = 30 * time.Second
	stopCommandTTL     = 2 * time.Minute
)

var errAgentSweep = errors.New("The agent sweep could not finish.")

// Sweep checks the start deadline at the supplied time and retries eligible stops.
func (s *Service) Sweep(ctx context.Context, now time.Time) error {
	return s.sweep(ctx, &now)
}

// RunSweep runs at startup and then at the configured interval until the worker is cancelled.
func (s *Service) RunSweep(ctx context.Context, report func(error)) {
	ticks := time.NewTicker(s.limits.Sweep)
	defer ticks.Stop()
	for ctx.Err() == nil {
		if err := s.sweep(ctx, nil); err != nil && ctx.Err() == nil && report != nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
		}
	}
}

func (s *Service) sweep(ctx context.Context, now *time.Time) error {
	var machineIDs []string
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT machine_id FROM agents
WHERE state = 'starting' AND start_id IS NOT NULL AND holds_folder
    AND created_at <= COALESCE($1::timestamptz, statement_timestamp()) - interval '8 minutes'
UNION
SELECT machine_id FROM agent_stop_intents WHERE command_id IS NULL
ORDER BY machine_id`, now)
		if err != nil {
			return err
		}
		machineIDs, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	}); err != nil {
		return errAgentSweep
	}

	var result error
	for _, machineID := range machineIDs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.sweepMachine(ctx, machineID, now); err != nil {
			result = errAgentSweep
		}
	}
	return result
}

type stopTarget struct {
	AgentID string
	StartID string
}

func (s *Service) sweepMachine(ctx context.Context, machineID string, now *time.Time) error {
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		machine, err := s.registry.Lock(ctx, tx, machineID)
		if errors.Is(err, machines.ErrNoMachine) {
			return nil
		}
		if err != nil {
			return err
		}
		var checkedAt time.Time
		if now == nil {
			if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&checkedAt); err != nil {
				return err
			}
		} else {
			checkedAt = *now
		}
		rows, err := tx.Query(ctx, `
SELECT id, start_id FROM agents
WHERE machine_id = $1 AND state = 'starting' AND start_id IS NOT NULL AND holds_folder
    AND created_at <= $2::timestamptz - interval '8 minutes'
ORDER BY id`, machineID, checkedAt)
		if err != nil {
			return err
		}
		overdue, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stopTarget])
		if err != nil {
			return err
		}
		for _, lead := range overdue {
			if err := s.failHeldLead(ctx, tx, machineID, lead.AgentID, lead.StartID, "start_timed_out", true, true, 1); err != nil {
				return err
			}
		}
		return s.queueHeldStops(ctx, tx, machine)
	})
}

func (s *Service) queueHeldStops(ctx context.Context, tx *store.Tx, machine machines.Machine) error {
	if s.commands == nil || machine.Approval != machines.ApprovalApproved {
		return nil
	}
	pending, err := pendingStops(ctx, tx, machine.ID)
	if err != nil || len(pending) == 0 {
		return err
	}
	presence, err := s.commands.Presence(ctx, tx, []string{machine.ID})
	if err != nil || !presence[machine.ID].Held {
		return err
	}
	return s.queueStopAttempts(ctx, tx, machine.ID, pending)
}

// StreamAdmitted retries pending stops for an approved stream that has finished replay.
func (s *Service) StreamAdmitted(ctx context.Context, tx *store.Tx, admission link.Admission) error {
	// The new connection closes the start gate until its inventory arrives.
	if err := recordMachineFinalLeads(ctx, tx, admission.MachineID); err != nil {
		return err
	}
	if !admission.Ready {
		return nil
	}
	return s.queueApprovedStops(ctx, tx, admission.MachineID)
}

func (s *Service) queueApprovedStops(ctx context.Context, tx *store.Tx, machineID string) error {
	if s.commands == nil {
		return nil
	}
	machine, err := s.registry.Get(ctx, tx, machineID)
	if err != nil || machine.Approval != machines.ApprovalApproved {
		return err
	}
	pending, err := pendingStops(ctx, tx, machineID)
	if err != nil {
		return err
	}
	return s.queueStopAttempts(ctx, tx, machineID, pending)
}

func pendingStops(ctx context.Context, tx *store.Tx, machineID string) ([]stopTarget, error) {
	rows, err := tx.Query(ctx, `
SELECT i.agent_id, i.start_id FROM agent_stop_intents i
WHERE i.machine_id = $1 AND i.command_id IS NULL
    AND (i.unknown_start OR EXISTS (
        SELECT FROM agents a
        WHERE a.machine_id = i.machine_id AND a.id = i.agent_id AND a.start_id = i.start_id
            AND a.holds_folder AND (i.owner_requested_by IS NOT NULL OR a.state IN ('failed', 'stopped'))
    ))
ORDER BY i.agent_id, i.start_id`, machineID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[stopTarget])
}

func (s *Service) queueStopAttempts(ctx context.Context, tx *store.Tx, machineID string, pending []stopTarget) error {
	for _, stop := range pending {
		if err := s.queueStopAttempt(ctx, tx, machineID, stop); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) queueStopAttempt(ctx context.Context, tx *store.Tx, machineID string, stop stopTarget) error {
	commandID, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{AgentId: stop.AgentID, StartId: stop.StartID}},
	}, s.limits.Stop)
	if err != nil {
		return err
	}
	return s.installStopCommand(ctx, tx, machineID, stop.AgentID, stop.StartID, commandID)
}
