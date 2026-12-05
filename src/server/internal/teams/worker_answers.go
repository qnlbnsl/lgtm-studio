package teams

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// WorkerAnswerer answers the tool answer_worker, by which a lead allows or denies a permission
// request of one of its workers. The Requests part implements it. Issue 1904.
type WorkerAnswerer interface {
	AnswerWorker(ctx context.Context, tx *store.Tx, machineID, leadID string, req *linkv1.AnswerWorkerRequest) (*linkv1.AnswerWorkerResult, error)
}

// SetWorkerAnswers installs the Requests part's answers of a lead. Call it once, before the server
// serves. Without it, answer_worker answers that the Requests part is not installed.
func (p *Part) SetWorkerAnswers(answers WorkerAnswerer) {
	parts := p.parts()
	parts.answers = answers
	p.workers = parts
}

// answerWorker answers answer_worker of a working lead, whose caller the Teams part checked.
func (p *Part) answerWorker(ctx context.Context, tx *store.Tx, machineID, leadID string, req *linkv1.AnswerWorkerRequest) (*linkv1.CallToolResponse, error) {
	answers := p.parts().answers
	if answers == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("The Requests part is not installed."))
	}
	// A worker that waits at a dialog of its program is listed with its own identifier, and only the
	// owner answers the dialog, in the worker's terminal (issue 1931).
	if p.workers != nil && req.GetRequestId() != "" {
		worker, err := p.workers.ReadWorker(ctx, tx, leadID, req.GetRequestId())
		var refusal *agents.WorkerRefusal
		switch {
		case errors.As(err, &refusal):
		case err != nil:
			return nil, err
		case worker.Wait != nil && worker.Wait.Dialog:
			return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_FOR_OWNER, Sentence: agents.DialogAnswerRefusal}
		}
	}
	result, err := answers.AnswerWorker(ctx, tx, machineID, leadID, req)
	if err != nil {
		return nil, err
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_AnswerWorker{AnswerWorker: result}}, nil
}
