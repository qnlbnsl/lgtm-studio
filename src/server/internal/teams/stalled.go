package teams

import (
	"context"
	"errors"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

type ownerStartKey struct{}

// notByLead reports whether nobody waits in a turn of the lead for this start.
func notByLead(ctx context.Context) bool { return fromQueue(ctx) || ctx.Value(ownerStartKey{}) != nil }

// StartForLead starts a worker that a person asked for, by the same rules as start_worker of the lead, who
// hears of it. A start without a place waits in the queue, and the reason comes back. The caller holds the
// lock of the lead's machine.
func (p *Part) StartForLead(ctx context.Context, tx *store.Tx, service *agents.Service, machineID, leadID string, request *linkv1.StartWorkerRequest) (waits string, err error) {
	if away, err := service.LockForStart(ctx, tx, machineID); err != nil {
		return "", err
	} else if away != "" {
		return "", ownerRefusal(away)
	}
	req := &linkv1.CallToolRequest{AgentId: leadID, Tool: &linkv1.CallToolRequest_StartWorker{StartWorker: request}}
	var reply *linkv1.CallToolResponse
	err = tx.Savepoint(ctx, func(child *store.Tx) error {
		if err := workflow.Authorize(ctx, child, req); err != nil {
			return err
		}
		var err error
		if reply, err = p.run(context.WithValue(ctx, ownerStartKey{}, true), child, machineID, req); err != nil || reply.GetStartWorker() == nil || p.Assigned == nil {
			return err
		}
		worker, task := assignment(req, reply)
		return p.Assigned(ctx, child, worker, task)
	})
	var full *agents.NoPlace
	switch {
	case errors.As(err, &full):
		queued, err := p.queueStart(ctx, tx, machineID, req, full)
		return queued.GetStartWorker().GetQueuedReason(), err
	case errors.Is(err, link.ErrAgentStartsNotReady):
		return "", ownerRefusal("The machine is not ready for a start.")
	case err != nil:
		if sentence, refused := refusalSentence(err); refused {
			return "", ownerRefusal(sentence)
		}
		return "", err
	}
	if refusal := reply.GetRefusal(); refusal != nil {
		return "", ownerRefusal(refusal.GetSentence())
	}
	started := reply.GetStartWorker()
	if started.GetState() == "waiting" {
		return "", nil
	}
	return "", service.SendNotice(ctx, tx, machineID, leadID, leadID, "The owner started "+started.GetName()+" for stalled work, with the worker_id "+started.GetWorkerId()+".")
}

func ownerRefusal(sentence string) error {
	return &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, Sentence: sentence}
}
