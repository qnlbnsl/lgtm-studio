package teams

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RepositoryChats handles agent writes in the transaction that records the tool receipt.
// Only the owner can answer a proposal.
type RepositoryChats interface {
	ProposeAgentPromotion(ctx context.Context, tx *store.Tx, chatID, goal string) (string, error)
	SetAgentReadUp(ctx context.Context, tx *store.Tx, repositoryID, text string) error
}

// SetRepositoryChats installs the repository chat tools before the server serves.
func (p *Part) SetRepositoryChats(chats RepositoryChats) {
	parts := p.parts()
	parts.chats = chats
	p.workers = parts
}

// Link authenticates the current start and holds the machine lock. The chat or
// repository project supplies the repository identifier. Promotion requires a chat.
func (p *Part) runRepositoryChat(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	chats := p.parts().chats
	if chats == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("The chat service is not installed."))
	}
	var chatID, repositoryID, state string
	err := tx.QueryRow(ctx, `
SELECT c.id, c.repository_id, a.state
FROM chats c JOIN agents a ON a.id = c.agent_id
JOIN repositories r ON r.id = c.repository_id AND NOT r.removed
WHERE a.id = $1 AND a.machine_id = $2
  AND c.scope = 'repository' AND c.promoted_project_id IS NULL`, req.GetAgentId(), machineID).
		Scan(&chatID, &repositoryID, &state)
	if errors.Is(err, pgx.ErrNoRows) && req.GetSetReadUp() != nil {
		// Neither the primary repository agent nor a direct import lead has a
		// chat row. Resolve the repository from the caller's own active project.
		err = tx.QueryRow(ctx, `
SELECT p.repository_id, a.state
FROM agents a JOIN projects p ON p.id = a.project_id AND p.lead_agent_id = a.id
JOIN repositories r ON r.id = p.repository_id AND NOT r.removed
WHERE a.id = $1 AND a.machine_id = $2 AND a.role = 'lead'
  AND NOT p.archived AND NOT p.deleted
  AND (p.kind = 'repository' OR (p.kind='import' AND p.machine_id=a.machine_id
       AND p.import_start_commit IS NOT NULL AND p.import_request_id IS NOT NULL
       AND EXISTS (SELECT 1 FROM project_stages ps WHERE ps.project_id=p.id AND ps.phase_id IN ('define','import'))))
  AND NOT EXISTS (SELECT 1 FROM chats c WHERE c.agent_id = a.id)`, req.GetAgentId(), machineID).
			Scan(&repositoryID, &state)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errNotARepositoryAgent
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_REPOSITORY_AGENT,
			Sentence: "Only a repository chat can use this tool."}
	}
	if err != nil {
		return nil, err
	}
	if state != "working" {
		return nil, errRepositoryAgentNotWorking
	}
	if proposal := req.GetProposePromotion(); proposal != nil {
		if !validToolText(proposal.Goal) {
			return nil, errProjectGoal
		}
		id, err := chats.ProposeAgentPromotion(ctx, tx, chatID, proposal.Goal)
		if err != nil {
			return nil, chatToolError(err)
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ProposePromotion{
			ProposePromotion: &linkv1.ProposePromotionResult{PromotionId: id},
		}}, nil
	}
	text := req.GetSetReadUp().GetText()
	if !validToolText(text) || len(text) > 16_384 {
		return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
			Sentence: "The read-up is blank, is not valid text, or is longer than 16,384 bytes."}
	}
	if req.GetSetReadUp().GetSingleProduct() {
		if err := recordSingleProduct(ctx, tx, req.GetAgentId(), machineID); err != nil {
			return nil, err
		}
	}
	if err := chats.SetAgentReadUp(ctx, tx, repositoryID, text); err != nil {
		return nil, chatToolError(err)
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_SetReadUp{SetReadUp: &linkv1.SetReadUpResult{}}}, nil
}

// A refusal rolls back the tool's savepoint and becomes a receipt. A storage or
// transport error still fails the call, so the client can retry it.
func chatToolError(err error) error {
	var refusal *connect.Error
	if errors.As(err, &refusal) {
		switch refusal.Code() {
		case connect.CodeInvalidArgument:
			return &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: refusal.Message()}
		case connect.CodeFailedPrecondition, connect.CodeNotFound:
			return &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, Sentence: refusal.Message()}
		}
	}
	return err
}
