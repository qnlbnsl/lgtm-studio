CREATE TABLE import_discovery (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    part text NOT NULL,
    state text NOT NULL DEFAULT 'pending',
    worker_id text NOT NULL DEFAULT '',
    detail text NOT NULL DEFAULT '',
    single_product boolean NOT NULL DEFAULT false,
    job_id text NOT NULL DEFAULT '',
    PRIMARY KEY (project_id, part)
);
CREATE INDEX import_discovery_jobs ON import_discovery (part, state, job_id);
CREATE UNIQUE INDEX import_discovery_worker ON import_discovery (worker_id) WHERE worker_id <> '';
