-- Why the workflow run of the agent leaves no room for the next job now. Empty when nothing holds it back.
ALTER TABLE test_runs ADD COLUMN waits_for text NOT NULL DEFAULT '';
