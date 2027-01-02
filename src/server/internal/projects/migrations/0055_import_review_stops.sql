-- A later stop of an idle reviewer must not invalidate a completed answer.
ALTER TABLE import_review_workers ADD COLUMN stopped boolean NOT NULL DEFAULT false;
ALTER TABLE import_review_workers ADD COLUMN retry_requested boolean NOT NULL DEFAULT false;

CREATE TABLE import_finding_overrides (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    manifest text NOT NULL,
    assignment_id text NOT NULL,
    finding_id text NOT NULL,
    finding text NOT NULL,
    reason text NOT NULL,
    recorded_at timestamptz NOT NULL,
    applied boolean NOT NULL DEFAULT false,
    PRIMARY KEY (project_id, manifest, assignment_id, finding_id)
);
