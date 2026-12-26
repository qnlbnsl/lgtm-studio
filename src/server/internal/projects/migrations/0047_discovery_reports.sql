-- The report that an explorer handed in during its turn. It stays with its explorer when another one
-- takes over the part. turn and call_id name the call that handed it in, so that an
-- older call that arrives late does not replace it.
CREATE TABLE import_discovery_reports (
    worker_id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    turn bigint NOT NULL,
    call_id text NOT NULL,
    report text NOT NULL
);
CREATE INDEX import_discovery_reports_project ON import_discovery_reports (project_id);
