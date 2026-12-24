package actions

import (
	"context"
	"errors"
	"strings"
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
	if a.ServerRestored {
		if err := p.discardRestored(ctx, tx, p.started); err != nil {
			return err
		}
	}
	// The machine may now have the missing commit. Wake its waiting
	// deliveries even if a previous search on other clones backed off.
	_, err := tx.Exec(ctx, `UPDATE studio_deliveries SET retry_at=0,attempts=0
 WHERE retry_at>0 AND (subscription_id IN (
  SELECT t.id FROM studio_action_triggers t JOIN repository_folders f ON f.repository_id=t.repository_id WHERE f.machine_id=$1)
 OR project_id IN (SELECT p.id FROM projects p JOIN agents a ON a.id=p.lead_agent_id WHERE a.machine_id=$1))`, a.MachineID)
	return err
}

const restoredReason = "The server database was restored."

func (p *Part) discardRestored(ctx context.Context, tx *store.Tx, before time.Time) error {
	// Claim pending deliveries first. A concurrent delivery that
	// wins the claim will be included in the following run query.
	rows, err := tx.Query(ctx, `SELECT d.event_key,d.subscription_id,'' AS run_id FROM studio_deliveries d
 JOIN action_triggers e ON e.key=d.event_key WHERE e.handled_at<=$1 ORDER BY e.handled_at,d.event_key,d.subscription_id`, before)
	if err != nil {
		return err
	}
	if err := p.skipWaiting(ctx, tx, rows, restoredReason); err != nil {
		return err
	}
	rows, err = tx.Query(ctx, `SELECT id,machine_id FROM action_runs WHERE state<=2 AND
 (created_at <= $1 OR studio_event_key IN (SELECT key FROM action_triggers WHERE handled_at <= $1))
 ORDER BY machine_id,id`, before)
	if err != nil {
		return err
	}
	type recovered struct{ ID, Machine string }
	runs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[recovered])
	if err != nil {
		return err
	}
	for _, run := range runs {
		// Lock the machine before the run, as in ordinary dispatch. Queue
		// the stop in the same transaction that frees the machine.
		if err := p.lock(ctx, tx, run.Machine); err != nil {
			return err
		}
		r, err := readRunRecord(ctx, tx, run.ID, true)
		if errors.Is(err, errNoRun) {
			continue
		}
		if err != nil {
			return err
		}
		if !open(r.state) {
			continue
		}
		if r.sent {
			if err := p.enqueueCancel(ctx, tx, r); err != nil && !errors.Is(err, link.ErrUnknownMachine) {
				return err
			}
		}
		if err := p.endRun(ctx, tx, r.id, web.RunState_RUN_STATE_CANCELLED, restoredReason, nil); err != nil {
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
		// Unix SQLite used to store device:inode. Adopt the new key once
		// without interpreting the format change as a restore. PostgreSQL
		// continues to use a pair of object identifiers.
		legacy := strings.Contains(prior, ":") && !strings.Contains(identity, ":")
		if prior != "" && prior != identity && !legacy {
			if err := p.discardRestored(ctx, tx, p.started); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO action_database(singleton,identity_key) VALUES(1,$1) ON CONFLICT(singleton) DO UPDATE SET identity_key=excluded.identity_key`, identity)
		return err
	})
}
