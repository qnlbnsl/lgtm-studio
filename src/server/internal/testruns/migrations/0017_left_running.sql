-- True for a job that was stopped or moved while its runner can still run it. The job keeps its place in the
-- workflow run until that runner reports its end or the owner removes the machine.
ALTER TABLE test_jobs ADD COLUMN left_running boolean NOT NULL DEFAULT false;
