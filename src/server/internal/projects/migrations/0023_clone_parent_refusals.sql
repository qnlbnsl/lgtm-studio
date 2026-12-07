-- A clone into a parent folder that the person chose can fail in two more ways: the parent is
-- missing, or the client's user cannot write to it. The guided first run of 2026-12-07.
ALTER TABLE repository_setups DROP CONSTRAINT repository_setups_failure_check;
ALTER TABLE repository_setups ADD CONSTRAINT repository_setups_failure_check CHECK (failure IN (
    'name_exists', 'path_not_usable', 'not_readable', 'clone_failed', 'timed_out',
    'unknown', 'not_taken', 'machine_removed', 'agent_refused', 'parent_missing', 'parent_not_writable'));
