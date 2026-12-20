-- Distinguish sustained memory pressure from a disconnected or busy runner.
ALTER TABLE test_jobs ADD COLUMN memory_wait_since timestamptz;
ALTER TABLE test_jobs ADD COLUMN memory_wait_gib bigint;
