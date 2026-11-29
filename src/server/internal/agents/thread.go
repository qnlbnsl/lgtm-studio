package agents

import (
	"context"
	"strconv"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// insertUserItem opens the turn at the number and revision allocated by the caller.
func insertUserItem(ctx context.Context, tx *store.Tx, agentID string, number, revision int64, text string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
VALUES ($1, $2, $2, transaction_timestamp(), $3, 'user', $4)`, agentID, number, revision, text)
	if err != nil {
		return err
	}
	return tx.Record(store.ChangeRef{
		Topic:  "agent_thread",
		Scope:  agentID,
		Key:    strconv.FormatInt(number, 10) + "/" + strconv.FormatInt(revision, 10),
		Change: store.Saved,
	})
}
