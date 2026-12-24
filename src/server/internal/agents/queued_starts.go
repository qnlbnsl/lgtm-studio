package agents

import (
	"context"
	"errors"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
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

// StopFinished stops the idle agent of a step that is over.
func (s *Service) StopFinished(ctx context.Context, tx *store.Tx, agentID string) error {
	return s.stopForWorkflow(ctx, tx, agentID, func(state string) bool { return state == "idle" })
}

// StopRevoked stops an agent that works under a revoked version, whatever it does now. The stop is
// kept for a machine that is away, and it leaves the agent's worktree.
func (s *Service) StopRevoked(ctx context.Context, tx *store.Tx, agentID string) error {
	return s.stopForWorkflow(ctx, tx, agentID, func(state string) bool { return state != "failed" && state != "stopped" })
}

func (s *Service) stopForWorkflow(ctx context.Context, tx *store.Tx, agentID string, stops func(state string) bool) error {
	var machineID string
	if err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1", agentID).Scan(&machineID); err != nil {
		return err
	}
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if err != nil {
		return err
	}
	target := actionLead{agentID: agentID}
	if err := tx.QueryRow(ctx, "SELECT start_id, state, active_turn FROM agents WHERE id = $1", agentID).
		Scan(&target.startID, &target.state, &target.activeTurn); err != nil {
		return err
	}
	if !stops(target.state) {
		return nil
	}
	return s.stopAgent(ctx, tx, machine, target)
}
