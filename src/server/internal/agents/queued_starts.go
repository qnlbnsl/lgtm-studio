package agents

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// LockForStart locks a machine for a start that waited, and returns the reason why the machine takes
// no start now, or an empty text.
func (s *Service) LockForStart(ctx context.Context, tx *store.Tx, machineID string) (string, error) {
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if errors.Is(err, machines.ErrNoMachine) || err == nil && machine.Approval != machines.ApprovalApproved {
		return "The machine is not approved.", nil
	}
	if err != nil {
		return "", err
	}
	const away = "The machine is not connected."
	if s.commands == nil {
		return away, nil
	}
	presence, err := s.commands.Presence(ctx, tx, []string{machineID})
	if err != nil {
		return "", err
	}
	if !presence[machineID].Held {
		return away, nil
	}
	if gate, ok := s.commands.(interface {
		AllowAgentStart(context.Context, *store.Tx, string) (bool, error)
	}); ok {
		ready, err := gate.AllowAgentStart(ctx, tx, machineID)
		if err != nil {
			return "", err
		}
		if !ready {
			return "The machine is not ready for a start.", nil
		}
	}
	return "", nil
}

// LockMachine locks a machine for the Workflow part. A machine that was removed has nothing to lock.
func (s *Service) LockMachine(ctx context.Context, tx *store.Tx, machineID string) error {
	_, err := s.registry.Lock(ctx, tx, machineID)
	if errors.Is(err, machines.ErrNoMachine) {
		return nil
	}
	return err
}

// CancelFirstStart ends the lead of a project whose first start waited for a place and does not come.
// The owner can resume it. The caller holds the lock of the machine.
func (s *Service) CancelFirstStart(ctx context.Context, tx *store.Tx, agentID, _ string) error {
	var waits bool
	var turn int64
	if err := tx.QueryRow(ctx, "SELECT state = 'starting' AND start_id IS NULL, last_turn FROM agents WHERE id = $1", agentID).Scan(&waits, &turn); err != nil || !waits {
		return err
	}
	return s.finishLeadState(ctx, tx, agentID, "stopped", "", false, false, turn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED, "")
}

// StopFinished stops the idle agent of a step that is over, and the lead of a run that ended. It is the
// one point where the server ends an agent whose work is done, so anything that such an agent still
// has to do goes before the stop here.
func (s *Service) StopFinished(ctx context.Context, tx *store.Tx, agentID string) error {
	machine, target, _, err := s.lockedTarget(ctx, tx, agentID)
	if err != nil || target.state != "idle" {
		return err
	}
	return s.stopAgent(ctx, tx, machine, target)
}

// lockedTarget locks the machine of an agent and reads the agent under it.
func (s *Service) lockedTarget(ctx context.Context, tx *store.Tx, agentID string) (machine machines.Machine, target actionLead, holds bool, err error) {
	var machineID string
	if err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1", agentID).Scan(&machineID); err != nil {
		return machine, target, false, err
	}
	if machine, err = s.registry.Lock(ctx, tx, machineID); err != nil {
		return machine, target, false, err
	}
	target.agentID = agentID
	err = tx.QueryRow(ctx, "SELECT start_id, state, active_turn, holds_folder FROM agents WHERE id = $1", agentID).
		Scan(&target.startID, &target.state, &target.activeTurn, &holds)
	return machine, target, holds, err
}

// StopRevoked stops every agent under a revoked version, whatever it does now. It runs in the write of
// the owner's decision, so after the decision no stop that would remove a checkout can be delivered. The
// stop is kept for a machine that is away, and it leaves the agent's worktree. An agent that ended and
// still holds its folder gets the same.
func (s *Service) StopRevoked(ctx context.Context, tx *store.Tx) error {
	ids, err := workflow.RevokedAgents(ctx, tx)
	if err != nil || len(ids) == 0 {
		return err
	}
	rows, err := tx.Query(ctx, "SELECT DISTINCT machine_id FROM agents WHERE id = ANY($1)", ids)
	if err != nil {
		return err
	}
	machineIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	slices.Sort(machineIDs)
	for _, id := range machineIDs {
		if err := s.LockMachine(ctx, tx, id); err != nil {
			return err
		}
	}
	// Every report of a machine takes its lock, so the list is read again under all of them. An agent
	// that came to another machine in between is left to the next look of the queue.
	if ids, err = workflow.RevokedAgents(ctx, tx); err != nil {
		return err
	}
	for _, id := range ids {
		var machineID string
		if err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1", id).Scan(&machineID); err != nil {
			return err
		}
		if !slices.Contains(machineIDs, machineID) {
			continue
		}
		if err := s.StopRevokedAgent(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// StopRevokedAgent stops one agent under a revoked version. The queue calls it for an agent that the
// write of the decision did not see.
func (s *Service) StopRevokedAgent(ctx context.Context, tx *store.Tx, agentID string) error {
	machine, target, holds, err := s.lockedTarget(ctx, tx, agentID)
	switch {
	case errors.Is(err, machines.ErrNoMachine):
		return nil
	case err != nil:
		return err
	case !target.final():
		return s.stopAgent(ctx, tx, machine, target)
	case holds && target.startID != nil:
		return s.requestStop(ctx, tx, machine, target)
	}
	return nil
}
