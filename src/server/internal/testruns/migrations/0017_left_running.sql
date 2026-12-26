-- True for a job that was stopped or moved while its runner can still run it. The job keeps its place in the
-- workflow run until that runner reports its end or the owner removes the machine.
ALTER TABLE test_jobs ADD COLUMN left_running boolean NOT NULL DEFAULT false;
-- Nothing says whether a runner took a stop that was sent before this step. A job whose end no runner reported
-- has no fault, or it was moved. Its runner gets the stop again and reports the end.
UPDATE test_jobs SET stop_sent = false, left_running = state <> 'sent'
WHERE stop_requested AND (state IN ('sent', 'moved') OR state = 'stopped' AND fault IS NULL)
    AND machine_id IN (SELECT id FROM machines WHERE approval = 'approved');
