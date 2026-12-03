-- The previews of projects and repositories. Stage 2, part 9, sprint G.
-- A preview is a command that a machine runs in a checkout, and the port that the product then
-- answers on. Its state is what the machine last reported.
CREATE TABLE previews (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$'),
    -- A preview belongs to a project, or to the main checkout of a repository.
    project_id text CHECK (project_id <> ''),
    repository_id text CHECK (repository_id <> ''),
    name text NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 64),
    command text NOT NULL CHECK (octet_length(command) BETWEEN 1 AND 1024),
    port integer NOT NULL CHECK (port BETWEEN 1 AND 65535),
    machine_id text NOT NULL CHECK (machine_id <> ''),
    state text NOT NULL DEFAULT 'stopped' CHECK (state IN ('stopped', 'starting', 'running', 'failed')),
    -- The last 2 KiB of a failed preview's output, and empty in every other state.
    error text NOT NULL DEFAULT '' CHECK (octet_length(error) <= 2048),
    started_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    CONSTRAINT previews_place CHECK ((project_id IS NULL) <> (repository_id IS NULL))
);

CREATE UNIQUE INDEX previews_project_name ON previews (project_id, name) WHERE project_id IS NOT NULL;
CREATE UNIQUE INDEX previews_repository_name ON previews (repository_id, name) WHERE repository_id IS NOT NULL;
CREATE INDEX previews_machine ON previews (machine_id);
