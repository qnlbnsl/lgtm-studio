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
