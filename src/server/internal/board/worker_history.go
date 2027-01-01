package board

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RepairWorker returns only the most recent reviewer of this exact subject.
// A second changes verdict from the same reviewer calls for fresh eyes.
func RepairWorker(ctx context.Context, tx *store.Tx, task string) (string, error) {
	var worker string
	err := tx.QueryRow(ctx, `WITH previous AS (
 SELECT r.id,r.completed_by_agent_id AS worker,r.verdict,r.number FROM tasks t
 JOIN tasks r ON r.subject_task_id=t.subject_task_id AND r.sprint_id=t.sprint_id
 WHERE t.id=$1 AND t.state='queued' AND r.state='done' AND r.number<t.number
 AND NOT EXISTS (SELECT FROM task_events e WHERE e.task_id=t.id AND e.kind IN ($3,$4))
 ORDER BY r.number DESC LIMIT 2)
 SELECT p.worker FROM previous p WHERE p.number=(SELECT max(number) FROM previous)
 AND p.verdict=$2 AND p.worker IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM tasks held WHERE held.holder_agent_id=p.worker)
 AND NOT EXISTS (SELECT 1 FROM task_events e WHERE e.agent_id=p.worker AND e.kind IN ($3,$4)
   AND e.at > (SELECT max(f.at) FROM task_events f WHERE f.task_id=p.id))
 AND NOT EXISTS (SELECT 1 FROM previous older WHERE older.number<p.number AND older.worker=p.worker AND older.verdict=$2)`,
		task, int32(linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES),
		int32(webv1.TaskEventKind_TASK_EVENT_KIND_CLAIMED), int32(webv1.TaskEventKind_TASK_EVENT_KIND_ASSIGNED)).Scan(&worker)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return worker, err
}

func retireWorker(ctx context.Context, tx *store.Tx, worker string) error {
	_, err := tx.Exec(ctx, `INSERT INTO worker_retirements(agent_id)
 SELECT id FROM agents a WHERE id=$1 AND role IN ('builder','test_writer','reviewer','team_lead')
 AND state NOT IN ('stopped','failed')
 AND NOT EXISTS (SELECT FROM tasks WHERE holder_agent_id=a.id)
 ON CONFLICT DO NOTHING`, worker)
	return err
}

const retirable = ` FROM worker_retirements r JOIN agents a ON a.id=r.agent_id
 WHERE a.state='idle' AND a.active_turn IS NULL AND a.role IN ('builder','test_writer','reviewer','team_lead')
 AND NOT EXISTS (SELECT FROM tasks t WHERE t.holder_agent_id=a.id)
 AND NOT EXISTS (SELECT FROM import_review_workers v WHERE v.worker_id=a.id AND v.answer IS NULL)
 AND NOT EXISTS (SELECT FROM agent_waiting_messages m WHERE m.agent_id=a.id)
 AND NOT EXISTS (SELECT FROM agent_waiting_notices n WHERE n.lead_id=a.id)
 AND NOT EXISTS (SELECT FROM posts p WHERE p.author_agent_id=a.id AND p.status=2 AND NOT p.purged)
 AND NOT EXISTS (SELECT FROM agent_stop_intents i WHERE i.agent_id=a.id)`

// RetireWorker marks an idle worker that its lead wants stopped. It reports whether RetireCompleted
// will stop the worker. Otherwise the caller stops it now.
func (b *Board) RetireWorker(ctx context.Context, tx *store.Tx, worker string) (bool, error) {
	if err := retireWorker(ctx, tx, worker); err != nil {
		return false, err
	}
	var retires bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1"+retirable+" AND a.id=$1)", worker).Scan(&retires)
	return retires, err
}

// RetireCompleted runs outside the transaction accepting a verdict. Take the
// machine lock before checking for a new assignment or messages. A slow stop
// must never hold up another worker's verdict or the runner's event queue.
func (b *Board) RetireCompleted(ctx context.Context, stop func(context.Context, *store.Tx, string, string, string) error) error {
	type target struct{ Machine, Lead, ID string }
	var list []target
	if err := b.db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		rows, err := q.Query(ctx, "SELECT a.machine_id,a.started_by_agent_id,a.id"+retirable+" ORDER BY a.id LIMIT 32")
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[target])
		return err
	}); err != nil {
		return err
	}
	var failure error
	for _, w := range list {
		if err := b.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if _, err := b.registry.Lock(ctx, tx, w.Machine); err != nil {
				return err
			}
			var id string
			err := tx.QueryRow(ctx, "SELECT a.id"+retirable+" AND a.id=$1 FOR UPDATE OF r", w.ID).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			return stop(ctx, tx, w.Machine, w.Lead, w.ID)
		}); err != nil {
			failure = err
		}
	}
	return failure
}
