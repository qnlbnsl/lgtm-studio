package board

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// An unavailable browser leaves the submission in verify. It must never
// consume a product repair or be inferred from an agent's free text.
func (b *Board) waitForReviewBrowser(ctx context.Context, tx *store.Tx, p project, id string, submission int, worker string) error {
	if _, err := tx.Exec(ctx, "DELETE FROM import_reviews WHERE worker_id=$1", worker); err != nil {
		return err
	}
	var attempts int
	err := tx.QueryRow(ctx, `INSERT INTO import_browser_waits(sprint_id,submission,attempts,waiting)
 VALUES($1,$2,1,1) ON CONFLICT (sprint_id) DO UPDATE SET submission=excluded.submission,waiting=1,
 attempts=CASE WHEN import_browser_waits.submission=excluded.submission THEN import_browser_waits.attempts+1 ELSE 1 END RETURNING attempts`, id, submission).Scan(&attempts)
	if err != nil {
		return err
	}
	if attempts > 2 {
		// A healthy endpoint with an unusable browser must not cause a loop.
		if _, err = tx.Exec(ctx, "UPDATE import_browser_waits SET waiting=2 WHERE sprint_id=$1", id); err != nil {
			return err
		}
	}
	if attempts == 1 || attempts == 3 {
		return b.tellProjectLead(ctx, tx, p, "Studio is waiting for its review browser. The submission and repair allowance are intact. Continue other work. Do not retry or request approval. Studio will notify you on recovery.")
	}
	return nil
}

// Never hold a transaction or machine lock during the network probe.
func (b *Board) WatchReviewBrowser(ctx context.Context, healthy func(context.Context) bool) {
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			_ = b.resumeBrowserReview(ctx, healthy)
		}
	}
}

func (b *Board) resumeBrowserReview(ctx context.Context, healthy func(context.Context) bool) error {
	var id, projectID string
	var submission, waiting int
	err := b.db.Read(ctx, func(ctx context.Context, q *store.ReadTx) error {
		return q.QueryRow(ctx, `SELECT w.sprint_id,s.project_id,w.submission,w.waiting FROM import_browser_waits w JOIN sprints s ON s.id=w.sprint_id JOIN projects p ON s.project_id=p.id
 WHERE w.waiting>0 AND s.phase_id='verify' AND NOT p.deleted AND NOT p.archived
 AND w.submission=(SELECT max(number) FROM sprint_outputs WHERE sprint_id=s.id AND phase_id='collect')
 ORDER BY w.waiting, w.sprint_id LIMIT 1`).Scan(&id, &projectID, &submission, &waiting)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	ok := healthy(ctx)
	if !ok && waiting == 1 || ok && waiting == 2 {
		return nil
	}
	return b.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if !ok {
			_, err := tx.Exec(ctx, "UPDATE import_browser_waits SET waiting=1 WHERE waiting=2")
			return err
		}
		p, found, err := b.lockProject(ctx, tx, projectID, false)
		if err != nil || !found {
			return err
		}
		result, err := tx.Exec(ctx, `UPDATE import_browser_waits SET waiting=0 WHERE sprint_id=$1 AND submission=$2 AND waiting=1
 AND EXISTS(SELECT 1 FROM sprints s JOIN projects p ON p.id=s.project_id WHERE s.id=$1 AND s.phase_id='verify' AND NOT p.deleted AND NOT p.archived)
 AND NOT EXISTS(SELECT 1 FROM import_reviews WHERE sprint_id=$1)`, id, submission)
		if err != nil || result.RowsAffected() == 0 {
			return err
		}
		team, err := sprintTeam(ctx, tx, id)
		if err != nil {
			return err
		}
		return b.tellProjectLead(ctx, tx, p, "The review browser is reachable. Resume the pending submission without repeating completed work. "+importReviewerStart(team))
	})
}
