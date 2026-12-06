-- The fixed reason of an errored run says why its attached folder was refused: the folder is gone,
-- is not a Git repository or holds another repository (issue 2033). The reason of migration 4 named
-- a folder without its attachment mark, which the owner removed on 2026-12-06.
ALTER TABLE test_runs DROP CONSTRAINT test_runs_failure_check;
UPDATE test_runs SET failure = 'other_repository' WHERE failure = 'folder_changed';
ALTER TABLE test_runs ADD CONSTRAINT test_runs_failure_check
    CHECK (failure IN ('folder_gone', 'not_a_git_repository', 'other_repository'));
