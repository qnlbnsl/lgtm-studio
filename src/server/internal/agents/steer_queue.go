package agents

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// keepUndeliveredSteer leaves a steering message that the machine did not deliver in the queue of
// waiting messages. The end of the running turn sends it as a prompt; an agent that is already
// idle gets it as a prompt at once. Rule 13 of the interactive parity design of 2026-12-04.
func (s *Service) keepUndeliveredSteer(ctx context.Context, tx *store.Tx, machineID string, target settlementTarget) error {
	lead, err := readLeadForReport(ctx, tx, machineID, target.agentID, target.startID)
	if err != nil || lead == nil || lead.final() || lead.activeTurn != nil {
		return err
	}
	var waits bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id = $1 AND item = $2 AND start_id = $3 AND NOT dispatched)`,
		target.agentID, target.turn, target.startID).Scan(&waits); err != nil || !waits {
		return err
	}
	_, err = s.promptWaitingMessage(ctx, tx, target.agentID, target.startID, 0)
	return err
}
