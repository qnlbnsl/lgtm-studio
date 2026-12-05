package agents

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// messagesHeld reports whether a message to the agent waits instead of reaching it: the owner
// holds the agent, or the agent is idle and its account is out of usage (issue 134).
func (s *Service) messagesHeld(ctx context.Context, tx *store.Tx, id string) (bool, error) {
	var held bool
	err := tx.QueryRow(ctx, "SELECT control <> $2 FROM agents WHERE id = $1", id, controlAgent).Scan(&held)
	if err != nil || held {
		return held, err
	}
	return s.idleOutOfUsage(ctx, tx, id)
}

func queueHeldMessage(ctx context.Context, tx *store.Tx, lead actionLead, origin MessageOrigin, text string, limited bool) (DeliveredMessage, error) {
	var waiting int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM agent_waiting_messages WHERE agent_id = $1", lead.agentID).Scan(&waiting); err != nil {
		return DeliveredMessage{}, err
	}
	if limited && waiting >= maxWaitingMessages {
		return DeliveredMessage{}, errActionMessagesWaiting
	}
	var item, revision int64
	if err := tx.QueryRow(ctx, `
UPDATE agents SET last_item_number = last_item_number + 1, thread_revision = thread_revision + 1
WHERE id = $1 RETURNING last_item_number, thread_revision`, lead.agentID).Scan(&item, &revision); err != nil {
		return DeliveredMessage{}, err
	}
	if err := insertMessageItem(ctx, tx, lead.agentID, *lead.startID, item, item, revision, origin, text); err != nil {
		return DeliveredMessage{}, err
	}
	_, err := tx.Exec(ctx, `
INSERT INTO agent_waiting_messages (agent_id, item, start_id, held_for_control) VALUES ($1, $2, $3, true)`,
		lead.agentID, item, *lead.startID)
	return DeliveredMessage{Turn: uint64(item), Item: uint64(item)}, err
}

// rebindWaitingMessages preserves undispatched work that was waiting at the writer boundary.
func rebindWaitingMessages(ctx context.Context, tx *store.Tx, id, startID string) error {
	_, err := tx.Exec(ctx, `
WITH rebound AS (
    UPDATE agent_waiting_messages SET start_id = $2, held_for_control = true
    WHERE agent_id = $1 AND NOT dispatched AND start_id <> $2 RETURNING item
)
UPDATE thread_items SET start_id = $2
WHERE agent_id = $1 AND number IN (SELECT item FROM rebound)`, id, startID)
	if err != nil {
		return err
	}
	var hasAttachments bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass('attachments') IS NOT NULL").Scan(&hasAttachments); err != nil || !hasAttachments {
		return err
	}
	_, err = tx.Exec(ctx, `
UPDATE attachments SET sent_start_id = $2 WHERE agent_id = $1 AND sent_start_id <> $2
AND sent_item IN (SELECT item FROM agent_waiting_messages WHERE agent_id = $1 AND start_id = $2 AND held_for_control)`, id, startID)
	return err
}
