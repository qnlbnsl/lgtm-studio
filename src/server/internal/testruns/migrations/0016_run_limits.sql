-- Why the workflow run of the agent leaves no room for the next job now. Empty when nothing holds it back.
ALTER TABLE test_runs ADD COLUMN waits_for text NOT NULL DEFAULT '';
-- True for a stopped job that ended on the page while its runner was away. The runner can still run it until
-- it gets the stop, and until then the job keeps its place in the workflow run.
ALTER TABLE test_jobs ADD COLUMN left_running boolean NOT NULL DEFAULT false;
