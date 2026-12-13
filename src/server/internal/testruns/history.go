package testruns

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	coldItemMilliseconds = 1000
	coldPrepMilliseconds = 60000
)

// itemEstimates returns the median of each item's samples and the median of the known items.
func itemEstimates(ctx context.Context, tx *store.Tx, job sentJob) (map[string]int64, int64, error) {
	rows, err := tx.Query(ctx, `
SELECT item, durations_ms FROM test_item_history
WHERE repository_id = $1 AND suite_key = $2 AND os = $3`, job.RepositoryID, job.SuiteKey, job.OS)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	known := make(map[string]int64)
	var times []int64
	for rows.Next() {
		var item string
		var samples []int32
		if err := rows.Scan(&item, &samples); err != nil {
			return nil, 0, err
		}
		slices.Sort(samples)
		n := len(samples)
		estimate := (int64(samples[(n-1)/2]) + int64(samples[n/2])) / 2
		known[item] = estimate
		times = append(times, estimate)
	}
	if len(times) == 0 {
		return known, coldItemMilliseconds, rows.Err()
	}
	slices.Sort(times)
	return known, (times[(len(times)-1)/2] + times[len(times)/2]) / 2, rows.Err()
}

func rememberItemTimes(ctx context.Context, tx *store.Tx, runID, repositoryID string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO test_item_history (repository_id, suite_key, os, item, durations_ms)
SELECT $2, suite_key, os, item, ARRAY[duration_ms] FROM test_results WHERE run_id = $1
ORDER BY suite_key, os, item
ON CONFLICT (repository_id, suite_key, os, item) DO UPDATE
SET durations_ms = (EXCLUDED.durations_ms || test_item_history.durations_ms)[1:5]`, runID, repositoryID)
	return err
}

func runnerPreparations(ctx context.Context, tx *store.Tx, job sentJob, machineIDs []string) (map[string]int32, error) {
	rows, err := tx.Query(ctx, `
SELECT DISTINCT ON (j.machine_id) j.machine_id, j.prepare_ms
FROM test_jobs j JOIN test_runs r ON r.id = j.run_id
WHERE r.repository_id = $1 AND r.class <> 'mutation' AND j.suite_key = $2 AND j.os = $3 AND j.machine_id = ANY($4)
  AND j.prepare_ms IS NOT NULL AND j.state = 'finished' AND j.list_job_id IS NULL
ORDER BY j.machine_id, j.ended_at DESC, j.id DESC`, job.RepositoryID, job.SuiteKey, job.OS, machineIDs)
	if err != nil {
		return nil, err
	}
	type preparation struct {
		MachineID string
		MS        int32
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[preparation])
	if err != nil {
		return nil, err
	}
	preparations := make(map[string]int32, len(found))
	for _, p := range found {
		preparations[p.MachineID] = p.MS
	}
	return preparations, nil
}

func proposeSuiteBudgets(ctx context.Context, tx *store.Tx, runID, repositoryID string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO test_budgets (repository_id, suite_key, proposed_suite_budget_seconds, proposed_from_run_id)
SELECT $2, l.suite_key, least($3::bigint, greatest(1, ((3 * sum(l.archived_test_ms)::bigint + 19999) / 20000)::bigint * 10)), $1
FROM test_legs l WHERE l.run_id = $1
GROUP BY l.suite_key
HAVING bool_and(l.state IN ('passed', 'over_budget')) AND sum(l.archived_items_done) > 0
ON CONFLICT (repository_id, suite_key) DO UPDATE SET
    proposed_suite_budget_seconds = EXCLUDED.proposed_suite_budget_seconds,
    proposed_from_run_id = EXCLUDED.proposed_from_run_id
WHERE test_budgets.suite_budget_seconds IS NULL AND test_budgets.proposed_suite_budget_seconds IS NULL`,
		runID, repositoryID, maxSuiteBudgetSeconds)
	return err
}

// summarizeResults keeps aggregate times and counts available after the details expire.
func summarizeResults(ctx context.Context, tx *store.Tx, runID string) error {
	if _, err := tx.Exec(ctx, `
UPDATE test_legs l SET archived_items_done = a.done, archived_items_failed = a.failed, archived_test_ms = a.total
FROM (SELECT suite_key, os, count(*) AS done, count(*) FILTER (WHERE outcome = ANY($2)) AS failed,
            sum(duration_ms) AS total
      FROM test_results WHERE run_id = $1 GROUP BY suite_key, os) a
WHERE l.run_id = $1 AND l.suite_key = a.suite_key AND l.os = a.os`, runID, failedOutcomes); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
UPDATE test_jobs j SET archived_items_done = a.done
FROM (SELECT job_id, count(*) AS done FROM test_results WHERE run_id = $1 GROUP BY job_id) a
WHERE j.id = a.job_id`, runID)
	return err
}
