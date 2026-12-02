-- Stage 1, part 5, a fix of the conformance review: a set-up whose clone is stored but whose
-- repository agent was refused keeps its row, failed with the reason "agent_refused".
ALTER TABLE repository_setups DROP CONSTRAINT repository_setups_failure_check;
ALTER TABLE repository_setups ADD CONSTRAINT repository_setups_failure_check CHECK (failure IN (
    'name_exists', 'path_not_usable', 'not_readable', 'clone_failed', 'timed_out',
    'unknown', 'not_taken', 'machine_removed', 'agent_refused'));
