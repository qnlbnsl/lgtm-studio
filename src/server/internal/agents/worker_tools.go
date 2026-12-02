package agents

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var (
	errWorkerBusy = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_WORKER_BUSY,
		"The worker is starting or stopping, or eight of its messages have not reached it yet.")
	errWorkerMessage = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		"The message is blank, is not valid text, or is longer than 32,768 bytes.")
)

// CheckToolCaller checks the caller of one of LGTM Studio's tools against its record: it is a
// lead of the machine, and it is working, because a tool is called inside a turn. A caller that
// breaks a rule returns a *WorkerRefusal.
func CheckToolCaller(ctx context.Context, q machines.Querier, machineID, agentID string) error {
	var role, state string
	err := q.QueryRow(ctx, "SELECT role, state FROM agents WHERE id = $1 AND machine_id = $2",
		agentID, machineID).Scan(&role, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return errWorkerNotALead
	}
	if err != nil {
		return err
	}
	if role != "lead" {
		return errWorkerNotALead
	}
	if state != "working" {
		return errWorkerNotWorking
	}
	return nil
}

// MessageWorker sends a lead's message to one of its workers with DeliverMessage, with the origin
// "agent" that names the lead. The caller holds the lock of the machine, and the machine is
// connected, because the call arrived on its current link. A message that breaks a rule returns a
// *WorkerRefusal before anything is written.
func (s *Service) MessageWorker(ctx context.Context, tx *store.Tx, machineID, leadID, workerID, text string) (DeliveredMessage, error) {
	worker, err := WorkerOf(ctx, tx, leadID, workerID)
	if err != nil {
		return DeliveredMessage{}, err
	}
	if worker.MachineID != machineID {
		return DeliveredMessage{}, errWorkerUnknown
	}
	origin := MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT, AgentID: leadID}
	delivered, err := s.DeliverMessage(ctx, tx, machineID, workerID, origin, text)
	switch {
	case err == nil:
		return delivered, nil
	case errors.Is(err, errMessageInvalid):
		return DeliveredMessage{}, errWorkerMessage
	case errors.Is(err, errActionEnded):
		return DeliveredMessage{}, errWorkerEnded
	case errors.Is(err, errActionStarting), errors.Is(err, errActionStopping), errors.Is(err, errActionMessagesWaiting):
		return DeliveredMessage{}, errWorkerBusy
	case errors.Is(err, errActionNoAgent):
		return DeliveredMessage{}, errWorkerUnknown
	default:
		return DeliveredMessage{}, err
	}
}

var errProjectUnknown = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PROJECT,
	"The project does not exist, or it is not a work project.")

// StopProject asks the stop of a work project's lead and of every living worker of the project,
// as the owner's StopAgent does for each, for the repository agent's tool stop_project. The
// Teams part checks first that the caller is the repository agent of the project's repository. A
// project on another machine than the caller's is locked here, after the caller's machine. An
// agent that has already ended is left as it is, so a project whose agents all ended is stopped
// without a change. A project that does not exist, or a repository project, returns a
// *WorkerRefusal of the kind unknown project.
func (s *Service) StopProject(ctx context.Context, tx *store.Tx, projectID string) error {
	var machineID string
	err := tx.QueryRow(ctx, "SELECT machine_id FROM projects WHERE id = $1 AND kind IS DISTINCT FROM 'repository'", projectID).Scan(&machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errProjectUnknown
	}
	if err != nil {
		return err
	}
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if err != nil {
		return err
	}
	// The lead comes first, then its workers in the order they were started.
	rows, err := tx.Query(ctx, `
SELECT id, start_id, state, active_turn FROM agents
WHERE project_id = $1 AND machine_id = $2 AND state NOT IN ('stopped', 'failed')
ORDER BY role <> 'lead', id`, projectID, machineID)
	if err != nil {
		return err
	}
	living, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (actionLead, error) {
		var target actionLead
		err := row.Scan(&target.agentID, &target.startID, &target.state, &target.activeTurn)
		return target, err
	})
	if err != nil {
		return err
	}
	for _, target := range living {
		if err := s.stopAgent(ctx, tx, machine, target); err != nil && !errors.Is(err, errActionEnded) {
			return err
		}
	}
	return nil
}
