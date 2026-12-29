-- The runner supplies the merge base with the delivery branch.
ALTER TABLE test_runs ADD COLUMN base_commit text NOT NULL DEFAULT '';
ALTER TABLE test_runs ADD COLUMN comparison_suite text NOT NULL DEFAULT '';
ALTER TABLE test_runs ADD COLUMN accepted_failures text NOT NULL DEFAULT '[]';
ALTER TABLE test_runs ADD COLUMN comparison_problem text NOT NULL DEFAULT '';
ALTER TABLE test_runs ADD COLUMN comparison_limited boolean NOT NULL DEFAULT false;
CREATE INDEX test_base_attempts ON test_runs (repository_id, commit, definition_sha256, comparison_suite)
    WHERE comparison_suite <> '';

-- Several tasks can wait for the same clean run. Keep the evidence on the
-- task independently of the retention of runs and their individual results.
CREATE TABLE test_run_comparisons (
    run_id text NOT NULL REFERENCES test_runs(id) ON DELETE CASCADE,
    suite_key text NOT NULL,
    base_run_id text NOT NULL REFERENCES test_runs(id) ON DELETE CASCADE,
    PRIMARY KEY (run_id, suite_key)
);
CREATE INDEX test_comparison_waiters ON test_run_comparisons (base_run_id);
ALTER TABLE test_task_runs ADD COLUMN accepted_failures text NOT NULL DEFAULT '[]';
ALTER TABLE test_task_runs ADD COLUMN base_commit text NOT NULL DEFAULT '';
