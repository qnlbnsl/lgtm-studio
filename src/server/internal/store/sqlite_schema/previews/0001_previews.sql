CREATE TABLE previews (
    id TEXT PRIMARY KEY CHECK (id REGEXP '^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$'),
    project_id TEXT CHECK (project_id <> ''),
    repository_id TEXT CHECK (repository_id <> ''),
    name TEXT NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 64),
    command TEXT NOT NULL CHECK (octet_length(command) BETWEEN 1 AND 1024),
    port INT NOT NULL CHECK (port BETWEEN 1 AND 65535),
    machine_id TEXT NOT NULL CHECK (machine_id <> ''),
    state TEXT NOT NULL DEFAULT 'stopped' CHECK (state IN ('stopped', 'starting', 'running', 'failed')),
    error TEXT NOT NULL DEFAULT '' CHECK (octet_length(error) <= 2048),
    started_at TEXT,
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    CONSTRAINT previews_place CHECK ((project_id IS NULL) <> (repository_id IS NULL))
) STRICT;

CREATE UNIQUE INDEX previews_project_name ON previews (project_id, name) WHERE project_id IS NOT NULL;

CREATE UNIQUE INDEX previews_repository_name ON previews (repository_id, name) WHERE repository_id IS NOT NULL;

CREATE INDEX previews_machine ON previews (machine_id);
