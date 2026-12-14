-- Preserve the previous deadline for jobs still waiting for their first runner.
-- A null timestamp will now mean a fitting runner was seen online.
UPDATE test_jobs SET offline_since = created_at
WHERE state = 'queued' AND machine_id IS NULL AND offline_since IS NULL;

-- Older dispatches did not save their exceptions. Keep the matching exceptions
-- available at upgrade, before any further edits. The leg holds the default.
UPDATE test_part_items
SET dispatch_budget_ms = b.budget_seconds * 1000
FROM test_jobs j
JOIN test_runs r ON r.id = j.run_id
JOIN test_budget_items b ON b.repository_id = r.repository_id AND b.suite_key = j.suite_key
WHERE test_part_items.job_id = j.id AND test_part_items.item = b.item
  AND j.kind = 'part' AND j.state = 'sent' AND r.finished_at IS NULL
  AND j.dispatch_test_budget_ms IS NULL AND test_part_items.dispatch_budget_ms IS NULL;
