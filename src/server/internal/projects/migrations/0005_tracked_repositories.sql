-- Stage 1, part 5, change b: tracked repositories and their set-up. The owner tracks a repository
-- by its link, and the repository may have no folder until a set-up clones it. A tracked
-- repository learns its main branch from its first clone, so its main branch may be empty until then.
ALTER TABLE repositories
    ADD COLUMN tracked boolean NOT NULL DEFAULT false,
    ADD COLUMN clone_link text CHECK (octet_length(clone_link) BETWEEN 1 AND 2048),
    DROP CONSTRAINT repositories_main_branch_check,
    ADD CONSTRAINT repositories_main_branch_check CHECK (main_branch <> '' OR tracked),
    ADD CONSTRAINT repositories_tracked_link CHECK (NOT tracked OR clone_link IS NOT NULL);

-- A set-up of a tracked repository while it clones, or after it failed. A clone that succeeded
-- removes its row. A new set-up replaces the row of a failed one.
CREATE TABLE repository_setups (
    repository_id text PRIMARY KEY REFERENCES repositories (id) ON DELETE CASCADE,
    operation_id text NOT NULL UNIQUE,
    command_id text NOT NULL UNIQUE,
    machine_id text NOT NULL,
    requested_name text NOT NULL CHECK (octet_length(requested_name) BETWEEN 1 AND 128),
    expected_root text NOT NULL CHECK (expected_root <> ''),
    state text NOT NULL CHECK (state IN ('cloning', 'failed')),
    failure text CHECK (failure IN (
        'name_exists', 'path_not_usable', 'not_readable', 'clone_failed', 'timed_out',
        'unknown', 'not_taken', 'machine_removed')),
    started_at timestamptz NOT NULL,
    harness text NOT NULL CHECK (octet_length(harness) BETWEEN 1 AND 32),
    model_id text,
    effort_id text,
    permission_level integer NOT NULL CHECK (permission_level BETWEEN 1 AND 5),
    CONSTRAINT repository_setups_failure CHECK ((state = 'cloning') = (failure IS NULL))
);

CREATE INDEX repository_setups_machine ON repository_setups (machine_id);
