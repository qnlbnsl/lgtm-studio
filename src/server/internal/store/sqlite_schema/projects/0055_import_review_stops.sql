-- A later stop of an idle reviewer must not invalidate a completed answer.
ALTER TABLE import_review_workers ADD COLUMN stopped INTEGER NOT NULL DEFAULT 0 CHECK (stopped IN (0,1));
ALTER TABLE import_review_workers ADD COLUMN retry_requested INTEGER NOT NULL DEFAULT 0 CHECK (retry_requested IN (0,1));

CREATE TABLE import_finding_overrides (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    manifest text NOT NULL,
    assignment_id text NOT NULL,
    finding_id text NOT NULL,
    finding text NOT NULL,
    reason text NOT NULL,
    recorded_at TEXT NOT NULL,
    applied INTEGER NOT NULL DEFAULT 0 CHECK (applied IN (0,1)),
    PRIMARY KEY (project_id, manifest, assignment_id, finding_id)
) STRICT;
