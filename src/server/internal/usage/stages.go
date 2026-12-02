package usage

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TurnOpened keeps the workflow stage of a turn that an agent began, so that the turn's tokens
// count under the stage that was current when the turn began. An empty stage is a turn outside a
// known stage. The Agents part calls it in the write that opens the turn.
func TurnOpened(ctx context.Context, tx *store.Tx, agentID, startID string, turn int64, stageKey string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO usage_open_turns (agent_id, start_id, turn, stage_key) VALUES ($1, $2, $3, $4)
ON CONFLICT (agent_id) DO UPDATE SET start_id = EXCLUDED.start_id, turn = EXCLUDED.turn, stage_key = EXCLUDED.stage_key`,
		agentID, startID, turn, stageKey)
	return err
}
