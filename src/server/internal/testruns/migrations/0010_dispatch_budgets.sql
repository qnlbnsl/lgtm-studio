-- Parts already sent at upgrade use the default held by the leg. New dispatches
-- hold their own default and any item exceptions alongside the queued commands.
ALTER TABLE test_jobs ADD COLUMN dispatch_test_budget_ms integer;
ALTER TABLE test_part_items ADD COLUMN dispatch_budget_ms integer;
