-- The report that an explorer handed in during its turn. It stays with its explorer when another one
-- takes over the part. turn is the turn that handed it in.
CREATE TABLE import_discovery_reports (
    worker_id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    turn bigint NOT NULL,
    report text NOT NULL
);
CREATE INDEX import_discovery_reports_project ON import_discovery_reports (project_id);
