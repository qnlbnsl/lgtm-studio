package link

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ErrAgentStartsNotReady refuses a new start while the machine's start gate is closed.
var ErrAgentStartsNotReady = store.NewDomainError("Agent starts are not ready.")

// AllowAgentStart reports whether the machine may store a new start.
// The caller must hold the machine lock in its write.
// The check reads approval and the inventory bit of the stream whose welcomed handle is live,
// and it then asks the single cleanup provider.
func (s *State) AllowAgentStart(ctx context.Context, tx *store.Tx, machineID string) (bool, error) {
	machine, err := s.registry.Get(ctx, tx, machineID)
	if errors.Is(err, machines.ErrNoMachine) {
		return false, ErrUnknownMachine
	}
	if err != nil {
		return false, err
	}
	if machine.Approval != machines.ApprovalApproved || !machine.RunsAgents {
		return false, nil
	}
	var streamID string
	err = tx.QueryRow(ctx, `
SELECT stream_id FROM link_connections WHERE machine_id = $1 AND agent_starts_received`, machineID).Scan(&streamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if s.hub == nil || !s.hub.Holds(machineID, streamID) {
		return false, nil
	}
	provider := s.cleanupProvider()
	if provider == nil {
		return false, nil
	}
	return provider(ctx, tx, machineID)
}

// requireAgentStartsReady applies the start gate inside EnqueueCommand.
func (s *State) requireAgentStartsReady(ctx context.Context, tx *store.Tx, machineID string) error {
	ready, err := s.AllowAgentStart(ctx, tx, machineID)
	if err != nil {
		return err
	}
	if !ready {
		return ErrAgentStartsNotReady
	}
	return nil
}

// freshInventory decides whether an event is the first valid inventory above the saved cutoff.
// The caller holds the machine lock and has checked the current stream and the contiguous number.
func freshInventory(machine machines.Machine, event *linkv1.Event, number, cutoff uint64, received bool) bool {
	report, ok := event.GetReport().(*linkv1.Event_AgentStarts)
	return ok && report != nil && machine.Approval == machines.ApprovalApproved &&
		number > cutoff && !received && proto.Size(event) <= agentcapacity.InventoryEventBytes && validAgentStarts(report.AgentStarts)
}

// validAgentStarts checks the snapshot shape without reading any part's records.
func validAgentStarts(report *linkv1.AgentStarts) bool {
	if report == nil || len(report.Starts) > agentcapacity.Max {
		return false
	}
	agents := make(map[string]struct{}, len(report.Starts))
	previous := ""
	for _, held := range report.Starts {
		if held == nil || !validReportAgent(held.AgentId, held.StartId, held.RunId) {
			return false
		}
		if previous != "" && held.StartId <= previous {
			return false
		}
		if _, duplicate := agents[held.AgentId]; duplicate {
			return false
		}
		agents[held.AgentId] = struct{}{}
		previous = held.StartId
	}
	return true
}

// applyInventory opens the bit and then runs the accepted inventory hooks in registration order.
func (s *State) applyInventory(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStarts) error {
	// The start gate opens before the inventory hooks, in the same write, so that a hook may enqueue
	// the automatic resumes of its agents. A hook that fails rolls the gate back with the write.
	if _, err := tx.Exec(ctx, `
UPDATE link_connections SET agent_starts_received = true WHERE machine_id = $1`, machineID); err != nil {
		return err
	}
	if err := s.dispatchAgentStarts(ctx, tx, machineID, report); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: outboxTopic, Key: machineID, Change: store.Saved})
}
