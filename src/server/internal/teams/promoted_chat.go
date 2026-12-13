package teams

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Link checks the start and the run. The lead tool set also serves team leads,
// so only the recorded project lead can read the imported part of its own thread.
func readPromotedChat(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	var through int64
	err := tx.QueryRow(ctx, `
SELECT a.promotion_source_last_item FROM agents a JOIN projects p ON p.id = a.project_id
WHERE a.id = $1 AND a.machine_id = $2 AND a.start_id = $3 AND a.run_id = $4
    AND a.role = 'lead' AND a.state = 'working' AND p.lead_agent_id = a.id
    AND p.kind = 'work' AND NOT p.deleted AND NOT p.archived
    AND a.promotion_source_agent_id IS NOT NULL AND a.promotion_source_last_item IS NOT NULL`,
		req.AgentId, machineID, req.StartId, req.RunId).Scan(&through)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD,
			Sentence: "Only the active lead of a project created from a repository chat can read that chat."}
	}
	if err != nil {
		return nil, err
	}
	if before := req.GetReadPromotedChat().Before; before != nil {
		number, err := strconv.ParseInt(*before, 10, 64)
		if err != nil || number <= 0 || strconv.FormatInt(number, 10) != *before {
			return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
				Sentence: "Use the previous page's next_before value or omit before for the newest page."}
		}
		through = min(through, number-1)
	}

	const pageMessages = 16
	rows, err := tx.Query(ctx, `
SELECT number, turn, kind, text FROM thread_items
WHERE agent_id = $1 AND number <= $2 AND text <> ''
    AND (kind = 'agent' OR (kind = 'user' AND coalesce(origin, 'owner') = 'owner'
        AND coalesce(delivery, 'sent') <> 'not_delivered' AND post_id IS NULL))
ORDER BY number DESC LIMIT $3`, req.AgentId, through, pageMessages+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := &linkv1.ReadPromotedChatResult{}
	remaining := 32 << 10 // One full owner message or agent reply always fits.
	for rows.Next() {
		var number, turn int64
		var kind, text string
		if err := rows.Scan(&number, &turn, &kind, &text); err != nil {
			return nil, err
		}
		if n := len(page.Messages); n == pageMessages || len(text) > remaining {
			if n == 0 {
				return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
					Sentence: "The saved message exceeds the chat tool's page limit."}
			}
			page.NextBefore = &page.Messages[n-1].Number
			break
		}
		author := linkv1.PromotedChatAuthor_PROMOTED_CHAT_AUTHOR_AGENT
		if kind == "user" {
			author = linkv1.PromotedChatAuthor_PROMOTED_CHAT_AUTHOR_OWNER
		}
		page.Messages = append(page.Messages, &linkv1.PromotedChatMessage{
			Number: strconv.FormatInt(number, 10), Turn: strconv.FormatInt(turn, 10), Author: author, Text: text,
		})
		remaining -= len(text)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.Reverse(page.Messages)
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadPromotedChat{ReadPromotedChat: page}}, nil
}
