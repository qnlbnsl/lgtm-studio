-- The retry that LGTM Studio starts for a workflow_run listener names the failed run that it retries,
-- so that the website can show it as that run's retry.
ALTER TABLE action_runs ADD COLUMN retry_of text REFERENCES action_runs (id) ON DELETE SET NULL;
