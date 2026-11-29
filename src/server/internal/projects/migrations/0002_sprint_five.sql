CREATE TABLE projects (
    id text PRIMARY KEY,
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE RESTRICT,
    folder_id text NOT NULL,
    machine_id text NOT NULL,
    lead_agent_id text NOT NULL UNIQUE,
    name text NOT NULL,
    goal text NOT NULL,
    branch text
);

CREATE INDEX projects_repository ON projects (repository_id);

ALTER TABLE repository_folders
    ADD COLUMN held_by_agent_id text,
    ADD COLUMN first_commit text;

CREATE UNIQUE INDEX repository_folders_holder
    ON repository_folders (held_by_agent_id) WHERE held_by_agent_id IS NOT NULL;
CREATE INDEX repository_folders_selection
    ON repository_folders (machine_id, repository_id, id COLLATE "C");

ALTER TABLE folder_operations
    ADD COLUMN requested_name text,
    ADD COLUMN expected_root text,
    ADD COLUMN deferred_outcome text,
    DROP CONSTRAINT folder_operations_kind_check,
    DROP CONSTRAINT folder_operations_state_check,
    DROP CONSTRAINT folder_operations_result,
    ADD CONSTRAINT folder_operations_kind_check CHECK (kind IN ('inspect', 'add', 'create')),
    ADD CONSTRAINT folder_operations_state_check CHECK (state IN ('open', 'unknown', 'succeeded', 'failed')),
    ADD CONSTRAINT folder_operations_creation_inputs CHECK (
        (kind = 'create' AND requested_name IS NOT NULL AND expected_root IS NOT NULL)
        OR (kind <> 'create' AND requested_name IS NULL AND expected_root IS NULL)
    ),
    ADD CONSTRAINT folder_operations_deferred CHECK (
        deferred_outcome IS NULL OR (kind = 'create' AND state = 'open')
    ),
    ADD CONSTRAINT folder_operations_creation_retention CHECK (
        kind <> 'create' OR state = 'open' OR retention_started_at IS NOT NULL
    ),
    ADD CONSTRAINT folder_operations_result CHECK (
        (state = 'open' AND reply IS NULL AND failure IS NULL AND retention_started_at IS NULL)
        OR (state = 'unknown' AND kind = 'create' AND reply IS NULL AND failure IS NOT DISTINCT FROM 'unknown')
        OR (state = 'succeeded' AND reply IS NOT NULL AND failure IS NULL)
        OR (state = 'failed' AND reply IS NULL AND failure IS NOT NULL)
    );

DROP INDEX folder_operations_open_machine;
CREATE INDEX folder_operations_removal_machine
    ON folder_operations (machine_id) WHERE state IN ('open', 'unknown');
