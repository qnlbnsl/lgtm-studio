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

ALTER TABLE import_review_workers ADD COLUMN reminded INTEGER NOT NULL DEFAULT 0 CHECK (reminded IN (0,1));

-- A new input key or a return to earlier files must not reset paid retries.
CREATE TABLE import_review_attempts (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    manifest text NOT NULL,
    automatic_used INTEGER NOT NULL DEFAULT 0 CHECK (automatic_used IN (0,1)),
    lead_retries integer NOT NULL DEFAULT 0,
    PRIMARY KEY (project_id, manifest)
) STRICT;
INSERT INTO import_review_attempts (project_id, manifest, automatic_used)
SELECT project_id, manifest, retried FROM import_candidate_reviews;
ALTER TABLE import_candidate_reviews DROP COLUMN retried;
