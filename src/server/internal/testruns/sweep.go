package testruns

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RunSweep runs the part's loop until the context ends. Each pass sends queued jobs to their
// runners, sends stop commands and delivers notices; every Sweep it also removes unused sources,
// the chunks of uploads that did not end, and the bell's entries of failed runs older than a day.
// A failed pass is logged and the next pass tries again.
func (p *Part) RunSweep(ctx context.Context) {
	ticker := time.NewTicker(p.limits.Tick)
	defer ticker.Stop()
	nextSweep := time.Now()
	var nextSchedule time.Time
	for {
		if err := p.pass(ctx); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "A pass of the test runs failed.", "error", err)
		}
		if !time.Now().Before(nextSweep) {
			if err := p.sweep(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "The sweep of test sources failed.", "error", err)
			}
			nextSweep = time.Now().Add(p.limits.Sweep)
		}
		if !time.Now().Before(nextSchedule) {
			if err := p.scheduleFullRuns(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "Checking for full test runs failed.", "error", err)
			}
			nextSchedule = time.Now().Add(15 * time.Second)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-p.wake:
		}
	}
}

// pass sends queued jobs, stop commands and notices once.
func (p *Part) pass(ctx context.Context) error {
	if err := p.moveOfflineJobs(ctx); err != nil {
		return err
	}
	if err := p.expirePackingRuns(ctx); err != nil {
		return err
	}
	if err := p.sendStops(ctx); err != nil {
		return err
	}
	if err := p.dispatch(ctx); err != nil {
		return err
	}
	if err := p.deliverImportDecisions(ctx); err != nil {
		return err
	}
	return p.deliverNotices(ctx)
}

// sweep removes the sources that no open run uses and that were not used for SourceIdle, then the
// oldest unused ones while the sources hold more than SourceTotal bytes (rule 21), the chunks of
// uploads older than UploadIdle that stored no source, and the bell's failed runs of more than a
// day.
func (p *Part) sweep(ctx context.Context) error {
	return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
DELETE FROM test_sources s
WHERE s.used_at < clock_timestamp() - make_interval(secs => $1)
AND NOT EXISTS (SELECT FROM test_runs r WHERE r.tree_id = s.tree_id AND r.finished_at IS NULL)`,
			p.limits.SourceIdle.Seconds()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
DELETE FROM test_sources s USING (
    SELECT tree_id, sum(size_bytes) OVER (ORDER BY used_at DESC, tree_id DESC) AS running
    FROM test_sources) ranked
WHERE s.tree_id = ranked.tree_id AND ranked.running > $1
AND NOT EXISTS (SELECT FROM test_runs r WHERE r.tree_id = s.tree_id AND r.finished_at IS NULL)`,
			p.limits.SourceTotal); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
DELETE FROM test_source_chunks c
WHERE NOT EXISTS (SELECT FROM test_sources s WHERE s.upload_id = c.upload_id)
AND c.written_at < clock_timestamp() - make_interval(secs => $1)`, p.limits.UploadIdle.Seconds()); err != nil {
			return err
		}
		expired, err := collectStrings(ctx, tx, `
UPDATE test_runs SET bell = false WHERE bell AND finished_at <= clock_timestamp() - interval '24 hours' RETURNING id`)
		if err != nil {
			return err
		}
		for _, id := range expired {
			if err := tx.RecordOnce(store.ChangeRef{Topic: bellTopic, Key: id, Change: store.Removed}); err != nil {
				return err
			}
		}
		return pruneTestRuns(ctx, tx)
	})
}

func pruneTestRuns(ctx context.Context, tx *store.Tx) error {
	// The run keeps its aggregate times and counts independently of item and list retention.
	if _, err := tx.Exec(ctx, `
DELETE FROM test_results i USING test_runs r
WHERE i.run_id = r.id AND r.finished_at < clock_timestamp() - interval '30 days';
DELETE FROM test_part_items i USING test_jobs j, test_runs r
WHERE i.job_id = j.id AND j.run_id = r.id AND r.finished_at < clock_timestamp() - interval '30 days';
DELETE FROM test_listed_items i USING test_jobs j, test_runs r
WHERE i.job_id = j.id AND j.run_id = r.id AND r.finished_at < clock_timestamp() - interval '30 days';
DELETE FROM test_list_pages i USING test_jobs j, test_runs r
WHERE i.job_id = j.id AND j.run_id = r.id AND r.finished_at < clock_timestamp() - interval '30 days'`); err != nil {
		return err
	}
	type expiredRun struct{ RepositoryID, ID string }
	rows, err := tx.Query(ctx, `
DELETE FROM test_runs WHERE finished_at < clock_timestamp() - interval '1 year'
RETURNING repository_id, id`)
	if err != nil {
		return err
	}
	expired, err := pgx.CollectRows(rows, pgx.RowToStructByPos[expiredRun])
	if err != nil {
		return err
	}
	for _, run := range expired {
		if err := tx.RecordOnce(store.ChangeRef{Topic: runsTopic, Scope: run.RepositoryID, Key: run.ID, Change: store.Removed}); err != nil {
			return err
		}
	}
	return nil
}

func (p *Part) expirePackingRuns(ctx context.Context) error {
	return p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		type packingRun struct{ RepositoryID, ID string }
		rows, err := tx.Query(ctx, `
SELECT repository_id, id FROM test_runs
WHERE packing_machine_id IS NOT NULL AND finished_at IS NULL
  AND created_at < clock_timestamp() - make_interval(secs => $1)
ORDER BY id LIMIT 100 FOR UPDATE SKIP LOCKED`, commandLifetime.Seconds())
		if err != nil {
			return err
		}
		runs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[packingRun])
		if err != nil {
			return err
		}
		for _, run := range runs {
			if err := failPackingRun(ctx, tx, run.RepositoryID, run.ID); err != nil {
				return err
			}
		}
		return nil
	})
}
