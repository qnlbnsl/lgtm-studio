-- The server computes this snapshot from the held archive and the approved
-- definition. Keep it even after the source and detailed results expire.
ALTER TABLE test_runs
    ADD COLUMN selection jsonb,
    ADD COLUMN selection_error text NOT NULL DEFAULT '',
    ADD COLUMN test_files jsonb NOT NULL DEFAULT '{}',
    ADD COLUMN test_hashes jsonb NOT NULL DEFAULT '{}';

-- A review freezes the accepted test content independently of run retention.
ALTER TABLE test_task_runs
    ADD COLUMN frozen_tests jsonb NOT NULL DEFAULT '{}';
