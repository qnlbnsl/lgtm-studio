package agents

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// CopyChatHistory runs under the machine lock after CreateLead and before BindLeadStart.
// The chat keeps its delivery queues, output producer identities and model assignments.
// The new lead gets the visible history and opens its own turn after the last reserved item.
func (s *Service) CopyChatHistory(ctx context.Context, tx *store.Tx, sourceID, leadID string) (uint64, string, error) {
	var lastItem, lastRevision int64
	if err := tx.QueryRow(ctx, `
SELECT last_item_number, thread_revision FROM agents
WHERE id = $1 AND role = 'repository_chat' AND chat_retired
    AND active_turn IS NULL AND state IN ('idle', 'stopped', 'failed')
FOR UPDATE`, sourceID).Scan(&lastItem, &lastRevision); err != nil {
		return 0, "", err
	}
	return copyHistory(ctx, tx, sourceID, leadID, lastItem, lastRevision)
}

// CopyImportHistory takes a point-in-time transcript under the machine lock.
// The repository lead stays available. Its native session, files, and any
// later output belong to that lead alone.
func (s *Service) CopyImportHistory(ctx context.Context, tx *store.Tx, sourceID, leadID string) (uint64, string, error) {
	var lastItem, lastRevision int64
	if err := tx.QueryRow(ctx, `
SELECT a.last_item_number,a.thread_revision FROM agents a
JOIN projects p ON p.lead_agent_id=a.id AND p.id=a.project_id
JOIN projects target ON target.repository_id=p.repository_id AND target.import_source_agent_id=a.id
WHERE a.id=$1 AND p.kind='repository' AND target.lead_agent_id=$2 AND target.machine_id=a.machine_id
 AND NOT p.deleted AND NOT p.archived FOR UPDATE OF a`, sourceID, leadID).Scan(&lastItem, &lastRevision); err != nil {
		return 0, "", err
	}
	return copyHistory(ctx, tx, sourceID, leadID, lastItem, lastRevision)
}

func copyHistory(ctx context.Context, tx *store.Tx, sourceID, leadID string, lastItem, lastRevision int64) (uint64, string, error) {
	opening, err := nextItemNumber(lastItem)
	if err != nil {
		return 0, "", err
	}
	revision, err := nextItemNumber(lastRevision)
	if err != nil {
		return 0, "", err
	}
	tag, err := tx.Exec(ctx, `
UPDATE agents SET promotion_source_agent_id = $2, promotion_source_last_item = $3,
    start_turn = $4, last_turn = $4, last_item_number = $4,
    thread_revision = $5, state_thread_revision = $5
WHERE id = $1 AND role = 'lead' AND state = 'starting' AND start_id IS NULL AND last_item_number = 1`,
		leadID, sourceID, lastItem, opening, revision)
	if err != nil {
		return 0, "", err
	}
	if tag.RowsAffected() != 1 {
		return 0, "", errLeadStartBinding
	}
	tag, err = tx.Exec(ctx, `
UPDATE thread_items SET number = $2, turn = $2, revision = $3
WHERE agent_id = $1 AND number = 1 AND kind = 'user' AND start_id IS NULL`, leadID, opening, revision)
	if err != nil {
		return 0, "", err
	}
	if tag.RowsAffected() != 1 {
		return 0, "", errLeadStartBinding
	}

	// Keep the original item numbers, including any gaps. The generated user_turn
	// column follows the copied turn and number, including for a compaction.
	const columns = `number, turn, began_at, revision, kind, text, tool_title, tool_status,
    tool_revision, note_kind, note_subject, origin, origin_agent_id, delivery, start_id,
    tool_kind, tool_preview, tool_output_bytes, tool_output_cut, request_id, message_references,
    post_id, terminal_turn_id, steps_phase, steps, answered_request_id`
	if _, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, `+columns+`)
SELECT $2, `+columns+` FROM thread_items WHERE agent_id = $1`, sourceID, leadID); err != nil {
		return 0, "", err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO thread_tool_outputs (agent_id, item_number, output)
SELECT $2, item_number, output FROM thread_tool_outputs WHERE agent_id = $1`, sourceID, leadID); err != nil {
		return 0, "", err
	}
	// The lead is new, so its first snapshot already contains every copied item.
	// Recording a change per historical item would exceed the feed limit for long chats.
	if err := recordThreadItemChange(ctx, tx, leadID, opening, revision); err != nil {
		return 0, "", err
	}
	handover, err := chatHandover(ctx, tx, sourceID)
	if err != nil {
		return 0, "", err
	}
	return uint64(opening), handover, nil
}

const chatHandoverBytes = 8 << 10

// chatHandover quotes recent agent replies in conversation order. Owner prompts,
// internal notes and tool results stay in the thread and are never replayed as input.
func chatHandover(ctx context.Context, tx *store.Tx, sourceID string) (string, error) {
	rows, err := tx.Query(ctx, `
SELECT text FROM thread_items WHERE agent_id = $1 AND kind = 'agent' AND text <> ''
ORDER BY number DESC LIMIT 8`, sourceID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var replies []string
	for rows.Next() {
		var reply string
		if err := rows.Scan(&reply); err != nil {
			return "", err
		}
		replies = append(replies, reply)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	slices.Reverse(replies)
	text := strings.Join(replies, "\n\n")
	if len(text) <= chatHandoverBytes {
		return text, nil
	}
	start := len(text) - chatHandoverBytes + len("…")
	for !utf8.RuneStart(text[start]) {
		start++
	}
	return "…" + text[start:], nil
}
