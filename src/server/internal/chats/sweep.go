package chats

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Sweep handles only the scopes with an agreed idle policy. Each stop has
// its own transaction so one unavailable machine cannot block the others.
func (s *Service) Sweep(ctx context.Context, now time.Time) error {
	if s.runtime == nil {
		return errUnavailable
	}
	cutoff := now.Add(-time.Hour)
	var ids []string
	err := s.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT c.agent_id FROM chats c JOIN agents a ON a.id = c.agent_id
WHERE c.scope IN ('repository','project') AND c.promoted_project_id IS NULL
  AND c.promotion_id IS NULL AND a.state = 'idle' AND a.active_turn IS NULL
  AND c.created_at <= $1 AND a.created_at <= $1
  AND (a.started_at IS NULL OR a.started_at <= $1)
  AND (a.last_output_at IS NULL OR a.last_output_at <= $1)
ORDER BY c.id`, cutoff)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	var failures []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := s.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			// Serialize with proposals and answers for this chat. The runtime
			// rechecks the latest agent activity under its machine lock.
			var chatID string
			err := tx.QueryRow(ctx, `
SELECT id FROM chats WHERE agent_id = $1
AND promoted_project_id IS NULL AND promotion_id IS NULL FOR UPDATE`, id).Scan(&chatID)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			return s.runtime.StopIdleChat(ctx, tx, id, cutoff)
		})
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (s *Service) RunSweep(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.Sweep(ctx, time.Now()); err != nil && ctx.Err() == nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
