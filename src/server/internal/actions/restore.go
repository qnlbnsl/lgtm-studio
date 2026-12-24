package actions

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The runner's acknowledgement can reveal an in-place rollback. Fence work
// from the recovered snapshot before Link can offer any stored commands.
// A second runner may reconnect much later, after new work was submitted.
func (p *Part) admitActions(ctx context.Context, tx *store.Tx, a link.Admission) error {
	if !a.ServerRestored {
		return nil
	}
	return p.discardRestored(ctx, tx, p.started)
}

func (p *Part) discardRestored(ctx context.Context, tx *store.Tx, before time.Time) error {
	if _, err := tx.Exec(ctx, `DELETE FROM studio_deliveries WHERE event_key IN
 (SELECT key FROM action_triggers WHERE handled_at <= $1)`, before); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id FROM action_runs WHERE state<=2 AND
 (created_at <= $1 OR studio_event_key IN (SELECT key FROM action_triggers WHERE handled_at <= $1))
 ORDER BY id FOR UPDATE`, before)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := p.endRun(ctx, tx, id, web.RunState_RUN_STATE_CANCELLED, "The server database was restored.", nil); err != nil {
			return err
		}
	}
	return nil
}

// ReconcileDatabase runs before dispatch or admission. A dump can contain
// queued work even if no runner has advanced its acknowledgement yet.
func (p *Part) ReconcileDatabase(ctx context.Context) error {
	return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		identity, err := p.store.DatabaseIdentity(ctx, tx)
		if err != nil {
			return err
		}
		var prior string
		if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT identity_key FROM action_database WHERE singleton=1),''),clock_timestamp()`).Scan(&prior, &p.started); err != nil {
			return err
		}
		if prior != "" && prior != identity {
			if err := p.discardRestored(ctx, tx, p.started); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO action_database(singleton,identity_key) VALUES(1,$1) ON CONFLICT(singleton) DO UPDATE SET identity_key=excluded.identity_key`, identity)
		return err
	})
}
