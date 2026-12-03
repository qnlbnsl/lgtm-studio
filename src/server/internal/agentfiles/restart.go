package agentfiles

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RestartFunc starts an agent again at its next idle moment, on its saved conversation, as a new
// secret of its sign-in does (part 6, rule 21). An idle agent starts again at once, and a working
// agent when its current turn ends. The Agents part provides it, and it runs in the caller's write.
type RestartFunc func(ctx context.Context, tx *store.Tx, agentID string) error

// SetRestart installs the Agents part's restart. Without it, RestartChangedAgents marks nothing.
// It is set before the server serves.
func (s *Service) SetRestart(restart RestartFunc) { s.restart = restart }

// restartChanged marks each living agent whose Setup changed for a restart (rules 38e to 38g). A
// stopped or failed agent is not marked, because its resume already gets the new files.
func (s *Service) restartChanged(ctx context.Context, tx *store.Tx) (uint32, error) {
	if s.restart == nil {
		return 0, nil
	}
	changed, err := changedAgents(ctx, tx)
	if err != nil {
		return 0, err
	}
	var marked uint32
	for _, agentID := range changed {
		if _, err := tx.Exec(ctx, `
INSERT INTO agent_setup_restarts (agent_id) VALUES ($1) ON CONFLICT (agent_id) DO NOTHING`, agentID); err != nil {
			return 0, err
		}
		if err := s.restart(ctx, tx, agentID); err != nil {
			return 0, err
		}
		marked++
	}
	return marked, recordAgentsChanged(tx)
}

// SetupRenewed reports, in the write that starts an agent again after a renewal, whether
// "Restart changed agents" asked for it, and forgets the mark. The Agents part then gives the
// thread the note THREAD_NOTE_KIND_SETUP_RENEWED (rule 38h).
func SetupRenewed(ctx context.Context, tx *store.Tx, agentID string) (bool, error) {
	var id string
	err := tx.QueryRow(ctx, "DELETE FROM agent_setup_restarts WHERE agent_id = $1 RETURNING agent_id", agentID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
