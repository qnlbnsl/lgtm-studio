-- The fixed reason of an errored run: a folder that is not the folder that was attached, which the
-- machine reports instead of packing its source (issue 1718, review m1).
ALTER TABLE test_runs ADD COLUMN failure text CHECK (failure IN ('folder_changed'));
