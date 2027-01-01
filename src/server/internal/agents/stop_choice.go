package agents

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// An option of a lead's question to the owner can name one agent to stop. When the owner chooses it,
// Studio stops that agent as the owner's Stop button does.

var (
	errStopChoiceUnknown = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_WORKER,
		"No agent of this project has that stop_agent_id. Read the task that it holds for its identifier.")
	errStopChoiceSelf = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		"stop_agent_id names you. End your turn when your work is done, or name another agent.")
	errStopChoiceLead = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		"stop_agent_id names the project's lead, which only the owner stops. Name a worker or a team lead.")
	errStopChoiceRole = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		"stop_agent_id names an agent that no lead started. Name a worker or a team lead.")
	errStopChoiceEnded = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_WORKER_ENDED,
		"The agent in stop_agent_id has already ended, so nothing has to be stopped. Go on without the question.")
)

// StopChoice checks that a lead may offer the owner to stop an agent, and returns the agent's name
// with the name of the lead that started it, as in "Builder 3 of Team lead 11".
func (s *Service) StopChoice(ctx context.Context, tx *store.Tx, leadID, agentID string) (string, error) {
	var name string
	var startedBy *string
	var projectLead, worker, ended bool
	err := tx.QueryRow(ctx, `
SELECT w.name, l.name, coalesce(p.lead_agent_id = w.id, false),
    w.role IN ('explorer', 'builder', 'test_writer', 'reviewer', 'team_lead'), `+board.EndedForGood("w")+`
FROM agents asker JOIN agents w ON w.project_id = asker.project_id JOIN projects p ON p.id = w.project_id
LEFT JOIN agents l ON l.id = w.started_by_agent_id
WHERE asker.id = $1 AND w.id = $2`, leadID, agentID).Scan(&name, &startedBy, &projectLead, &worker, &ended)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", errStopChoiceUnknown
	case err != nil:
		return "", err
	case agentID == leadID:
		return "", errStopChoiceSelf
	case projectLead:
		return "", errStopChoiceLead
	case !worker || startedBy == nil:
		return "", errStopChoiceRole
	case ended:
		return "", errStopChoiceEnded
	}
	return name + " of " + *startedBy, nil
}

// StopChosen stops the agent that the owner chose in a lead's question, and returns what the lead
// reads about it. The agent is called by the name that the owner saw. The caller holds the lock of
// the lead's machine.
func (s *Service) StopChosen(ctx context.Context, tx *store.Tx, leadID, agentID, name string) (string, error) {
	var machineID string
	if err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1", agentID).Scan(&machineID); err != nil {
		return "", err
	}
	machine, lockErr := s.registry.TryLock(ctx, tx, machineID)
	if lockErr != nil && !errors.Is(lockErr, machines.ErrNoMachine) {
		return "", lockErr
	}
	target := actionLead{agentID: agentID}
	var ended, ownWorker bool
	if err := tx.QueryRow(ctx, `
SELECT start_id, state, active_turn, `+board.EndedForGood("a")+`, coalesce(started_by_agent_id = $2, false) AND role <> 'explorer'
FROM agents a WHERE id = $1`, agentID, leadID).Scan(&target.startID, &target.state, &target.activeTurn, &ended, &ownWorker); err != nil {
		return "", err
	}
	if ended {
		return name + " had already ended, so LGTM Studio stopped nothing.", nil
	}
	if lockErr != nil {
		return "", lockErr
	}
	// A refused stop leaves no trace of the owner's stop.
	err := tx.Savepoint(ctx, func(tx *store.Tx) error { return s.ownerStopAgent(ctx, tx, machine, target) })
	if errors.Is(err, errActionEnded) {
		return name + " does not run at this moment, and LGTM Studio starts it again by itself. It is not stopped. Ask again when it runs.", nil
	}
	if err != nil {
		return "", err
	}
	if err := tx.QueryRow(ctx, "SELECT "+board.EndedForGood("a")+" FROM agents a WHERE id = $1", agentID).Scan(&ended); err != nil {
		return "", err
	}
	if ended {
		return name + " was not running, and LGTM Studio does not start it again.", nil
	}
	// The lead that started a worker hears of its end already.
	if !ownWorker {
		if err := s.awaitEnd(ctx, tx, machineID, agentID, leadID); err != nil {
			return "", err
		}
	}
	held, err := s.actionMachineHeld(ctx, tx, machine)
	if err != nil {
		return "", err
	}
	if !held {
		return "The machine of " + name + " is not connected, so the agent is not stopped yet. " +
			"LGTM Studio stops it when the machine connects again. Another message tells you when it has ended.", nil
	}
	return "LGTM Studio is stopping " + name + ". It has not ended yet. Another message tells you when it has ended.", nil
}

// awaitEnd lets a lead hear when an agent that another lead started has ended. The caller holds the
// lock of the agent's machine.
func (s *Service) awaitEnd(ctx context.Context, tx *store.Tx, machineID, agentID, leadID string) error {
	if s.Closings == nil {
		return nil
	}
	if err := s.Closings.AwaitPlace(ctx, tx, machineID, agentID, leadID); err != nil {
		return err
	}
	return s.placesFreed(ctx, tx, machineID)
}
