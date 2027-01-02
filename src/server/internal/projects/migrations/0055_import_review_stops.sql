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

ALTER TABLE import_review_workers ADD COLUMN reminded boolean NOT NULL DEFAULT false;

-- A new input key or a return to earlier files must not reset paid retries.
CREATE TABLE import_review_attempts (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    manifest text NOT NULL,
    automatic_used boolean NOT NULL DEFAULT false,
    lead_retries integer NOT NULL DEFAULT 0,
    PRIMARY KEY (project_id, manifest)
);
INSERT INTO import_review_attempts (project_id, manifest, automatic_used)
SELECT project_id, manifest, retried FROM import_candidate_reviews;
ALTER TABLE import_candidate_reviews DROP COLUMN retried;
