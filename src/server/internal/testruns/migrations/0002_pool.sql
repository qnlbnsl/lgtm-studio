-- A pool part owns an ordered subset of the list, even when it has no prepared folder to reuse.
ALTER TABLE test_jobs DROP CONSTRAINT test_jobs_state_check;
ALTER TABLE test_jobs ADD CONSTRAINT test_jobs_state_check
    CHECK (state IN ('queued', 'sent', 'finished', 'errored', 'stopped', 'moved'));
ALTER TABLE test_jobs
    ADD COLUMN planned_ms bigint NOT NULL DEFAULT 0,
    ADD COLUMN offline_since timestamptz,
    ADD COLUMN archived_items_done integer NOT NULL DEFAULT 0;
CREATE TABLE test_part_items (
    job_id text NOT NULL REFERENCES test_jobs (id) ON DELETE CASCADE,
    position integer NOT NULL,
    item text NOT NULL,
    PRIMARY KEY (job_id, item),
    UNIQUE (job_id, position)
);

-- The earlier scheduler gave the entire list to each leg's only part.
INSERT INTO test_part_items (job_id, position, item)
SELECT p.id, row_number() OVER (PARTITION BY p.id ORDER BY i.item) - 1, i.item
FROM test_jobs p
JOIN test_jobs l USING (run_id, suite_key, os)
JOIN test_listed_items i ON i.job_id = l.id
WHERE p.kind = 'part' AND p.state IN ('queued', 'sent') AND l.kind = 'list';

-- A recent sample window survives removal of detailed results and of the run summary.
CREATE TABLE test_item_history (
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    suite_key text NOT NULL,
    os text NOT NULL,
    item text NOT NULL,
    durations_ms integer[] NOT NULL CHECK (cardinality(durations_ms) BETWEEN 1 AND 5),
    PRIMARY KEY (repository_id, suite_key, os, item)
);

ALTER TABLE test_legs
    ADD COLUMN archived_items_done integer NOT NULL DEFAULT 0,
    ADD COLUMN archived_items_failed integer NOT NULL DEFAULT 0,
    ADD COLUMN archived_test_ms bigint NOT NULL DEFAULT 0;
ALTER TABLE test_runs
    ADD COLUMN packing_machine_id text,
    ADD COLUMN requested_suites text[] NOT NULL DEFAULT '{}';

CREATE INDEX test_runs_finished ON test_runs (finished_at) WHERE finished_at IS NOT NULL;
CREATE INDEX test_runs_tree ON test_runs (repository_id, tree_id, created_at DESC, id DESC);
CREATE INDEX test_jobs_preparation ON test_jobs (suite_key, os, machine_id, ended_at DESC)
    WHERE prepare_ms IS NOT NULL AND state = 'finished';

-- The Board keeps the identity and times it used to admit a task after the run has expired.
CREATE TABLE test_task_runs (
    task_id text PRIMARY KEY,
    run_id text NOT NULL,
    test_ms bigint NOT NULL,
    wall_ms bigint NOT NULL
);

-- Earlier completed runs already have detailed results. Populate the counters before their expiry.
UPDATE test_legs l SET archived_items_done = a.done, archived_items_failed = a.failed, archived_test_ms = a.total
FROM (
    SELECT i.run_id, i.suite_key, i.os, count(*) AS done, count(*) FILTER (WHERE i.outcome IN (2, 4, 5, 6, 7)) AS failed,
        sum(i.duration_ms) AS total
    FROM test_results i JOIN test_runs r ON r.id = i.run_id
    WHERE r.finished_at IS NOT NULL GROUP BY i.run_id, i.suite_key, i.os
) a WHERE (l.run_id, l.suite_key, l.os) = (a.run_id, a.suite_key, a.os);

UPDATE test_jobs j SET archived_items_done = a.done FROM (
    SELECT i.job_id, count(*) AS done FROM test_results i JOIN test_runs r ON r.id = i.run_id
    WHERE r.finished_at IS NOT NULL GROUP BY i.job_id
) a WHERE j.id = a.job_id;

INSERT INTO test_item_history (repository_id, suite_key, os, item, durations_ms)
SELECT r.repository_id, i.suite_key, i.os, i.item,
    (array_agg(i.duration_ms ORDER BY r.finished_at DESC, r.id DESC))[1:5]
FROM test_results i JOIN test_runs r ON r.id = i.run_id
WHERE r.finished_at IS NOT NULL
GROUP BY r.repository_id, i.suite_key, i.os, i.item;
