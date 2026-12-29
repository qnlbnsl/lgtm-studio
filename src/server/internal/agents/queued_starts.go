package agents

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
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
	away := "The machine " + machine.Name + " is not connected."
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
			return "The machine " + machine.Name + " is not ready for a start.", nil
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
// The owner can resume it. A lead whose start was refused failed for that reason, and any other one is
// stopped. The caller holds the lock of the machine.
func (s *Service) CancelFirstStart(ctx context.Context, tx *store.Tx, agentID, failure, reason string) error {
	var waits bool
	var turn int64
	if err := tx.QueryRow(ctx, "SELECT state = 'starting' AND start_id IS NULL, last_turn FROM agents WHERE id = $1", agentID).Scan(&waits, &turn); err != nil || !waits {
		return err
	}
	if failure != "" {
		return s.finishLeadState(ctx, tx, agentID, "failed", failure, true, false, turn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED, truncateSubject(reason))
	}
	return s.finishLeadState(ctx, tx, agentID, "stopped", "", false, false, turn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED, "")
}

// MakeRoom ends the finished agents of a run, its lead among them, for a start of the run that nothing but
// the full machine or a full limit refuses now. An agent stays when its place is not the one that the start
// needs. MakeRoom returns why the start still waits. The caller tried the start in this write and holds the lock of the machine.
func (s *Service) MakeRoom(ctx context.Context, tx *store.Tx, runID, machineID string, full workflow.Full) (string, error) {
	ids, err := workflow.Finished(ctx, tx, runID, machineID, "")
	if err != nil {
		return "", err
	}
	reason := full.Reason
	for _, id := range ids {
		if holds, err := full.HeldBy(ctx, tx, id); err != nil {
			return "", err
		} else if !holds {
			continue
		}
		if keeps, err := s.StopFinished(ctx, tx, id, runID); err != nil {
			return "", err
		} else if keeps != "" && keeps != workflow.MachineFull {
			reason = keeps
		}
	}
	return reason, nil
}

// StopFinished stops an idle agent whose work is over, and returns why it keeps its place when it does. It
// is the one point where the server ends such an agent, so anything that the agent still has to do goes
// before the stop here. Its runner can still refuse the stop, for what only the terminal shows. The stop leaves the folder as it is while the run goes on. After the run,
// StopFinished gives back the folder of an agent that ended before.
//
// The caller can have found the agent in an earlier read, so its work must still be over under the lock of
// the machine. The run is the one whose start needs the place, or empty when nothing waits for it.
//
// An agent that owes its closing report is asked for it as the last thing before the stop, and stays idle
// after that turn. The next check of the queue comes back here and decides anew, because the start that
// needed the place can be gone by then.
func (s *Service) StopFinished(ctx context.Context, tx *store.Tx, agentID, runID string) (string, error) {
	machine, target, holds, err := s.lockedTarget(ctx, tx, agentID)
	if errors.Is(err, machines.ErrNoMachine) {
		_, err = workflow.KeepFolder(ctx, tx, agentID)
		return "", err
	}
	if err != nil || target.startID == nil {
		return "", err
	}
	if waits, err := awaitingPause(ctx, tx, agentID); err != nil || waits {
		return "", err
	}
	if still, err := workflow.Finished(ctx, tx, runID, machine.ID, agentID); err != nil || len(still) == 0 {
		return "", err
	}
	switch {
	case target.state == "idle":
		if stopping, err := Stopping(ctx, tx, machine.ID, agentID, *target.startID); err != nil || stopping {
			return "", err
		}
		if keeps, err := s.unfinished(ctx, tx, agentID); err != nil || keeps != "" {
			return keeps, err
		}
		now, err := stopRequestTime(ctx, tx)
		if err != nil {
			return "", err
		}
		if name, holds, err := workflow.RefusedStop(ctx, tx, agentID, now.Add(-stopRetry)); err != nil || holds != "" {
			return "No place is free, and " + name + " stays. " + holds, err
		}
		if step, err := s.settleSession(ctx, tx, machine.ID, agentID, false); err != nil || step != closingSettled {
			return workflow.MachineFull, err
		}
	case !target.final() || holds:
		return "", nil
	}
	if target.keepCheckout, err = workflow.KeepFolder(ctx, tx, agentID); err != nil {
		return "", err
	}
	if target.finished = !target.final(); target.finished {
		return "", s.stopAgent(ctx, tx, machine, target)
	}
	if target.keepCheckout {
		return "", nil
	}
	// The agent holds its folder again until the machine reports that the folder is released.
	if _, err := tx.Exec(ctx, "UPDATE agents SET holds_folder = true WHERE id = $1", agentID); err != nil {
		return "", err
	}
	return "", s.requestStop(ctx, tx, machine, target)
}

// unfinished says what an idle agent still has open that its stop would end: a request or a dialog that
// waits for the owner, also a dialog that is too new to be shown as a wait, a message or an answer of the owner that it has not read, or a change of its run
// mode or its sign-in that is under way.
func (s *Service) unfinished(ctx context.Context, tx *store.Tx, agentID string) (string, error) {
	var name string
	var dialog, unread, changing bool
	if err := tx.QueryRow(ctx, `
SELECT a.name, a.terminal_state = $2, EXISTS (SELECT 1 FROM agent_waiting_messages m WHERE m.agent_id = a.id)
    OR EXISTS (SELECT 1 FROM agent_waiting_notices n WHERE n.lead_id = a.id AND n.origin = 'owner'),
    a.handoff_mode IS NOT NULL OR a.sign_in_renewal IS NOT NULL
FROM agents a WHERE a.id = $1`, agentID, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING).Scan(&name, &dialog, &unread, &changing); err != nil {
		return "", err
	}
	waits, err := s.waitsOf(ctx, tx, []string{agentID}, []string{agentID})
	switch {
	case err != nil:
		return "", err
	case dialog || len(waits[agentID]) > 0:
		return "No place is free, and " + name + " waits for the owner's answer.", nil
	case unread:
		return "No place is free, and " + name + " has a message of the owner to answer.", nil
	case changing:
		return workflow.MachineFull, nil
	}
	return "", nil
}

// stopRefused keeps a finished agent whose terminal holds something that the stop would end, such as unsent
// text of the owner. The agent keeps its place, and the server asks again later. A stop that somebody asked
// for meanwhile stays.
func (s *Service) stopRefused(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentIdleClose) error {
	intent, err := readStopIntent(ctx, tx, machineID, report.GetAgentId(), report.GetStartId())
	if err != nil || !intent.mayRefuse() {
		return err
	}
	if err := s.deleteStopIntent(ctx, tx, machineID, report.GetAgentId(), report.GetStartId()); err != nil {
		return err
	}
	now, err := stopRequestTime(ctx, tx)
	if err != nil {
		return err
	}
	if err := workflow.RefuseStop(ctx, tx, report.GetAgentId(), report.GetCause(), now); err != nil {
		return err
	}
	return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", report.GetAgentId())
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
