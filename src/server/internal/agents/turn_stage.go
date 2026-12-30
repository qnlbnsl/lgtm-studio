package agents

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TurnOpenedFunc hears each turn that the server makes an agent's active turn, in the write that
// opens it. The app wires the Usage part in, so that a turn's tokens count under the workflow stage
// that was current when the turn began.
type TurnOpenedFunc func(ctx context.Context, tx *store.Tx, agentID, startID string, turn int64) error

// SetTurnOpened installs the hook of opened turns before the service starts serving. Without it a
// turn's opening is not reported.
func (s *Service) SetTurnOpened(opened TurnOpenedFunc) {
	s.turnOpened = opened
}

// openedTurn reports a turn that became the agent's active turn. The first turn of an assignment owes
// its closing report.
func (s *Service) openedTurn(ctx context.Context, tx *store.Tx, agentID, startID string, turn int64) error {
	if s.WorkerBoard != nil {
		if err := board.ReopenMemberTeam(ctx, tx, agentID); err != nil {
			return err
		}
	}
	if s.Closings != nil {
		if err := s.Closings.Began(ctx, tx, agentID, turn); err != nil {
			return err
		}
	}
	if s.turnOpened == nil {
		return nil
	}
	return s.turnOpened(ctx, tx, agentID, startID, turn)
}
