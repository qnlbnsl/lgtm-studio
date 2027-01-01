-- The owning runner computes the verdict. The server retains its receipt
-- and the worker responsible for each answer on the frozen commit.
CREATE TABLE import_candidate_reviews (
    project_id text PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    commit_id text NOT NULL,
    input_key text NOT NULL,
    scope_revision text NOT NULL,
    manifest text NOT NULL,
    verdict text NOT NULL DEFAULT '',
    retried INTEGER NOT NULL DEFAULT 0 CHECK (retried IN (0,1)),
    last_wait text NOT NULL DEFAULT '',
    blocked_assignment text NOT NULL DEFAULT '',
    reviewer_grant text NOT NULL DEFAULT '',
    pending BLOB,
    previous_review BLOB,
    review BLOB,
    problem text NOT NULL DEFAULT ''
) STRICT;
CREATE TABLE import_review_workers (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    assignment_id text NOT NULL,
    manifest text NOT NULL,
    area text NOT NULL,
    worker_id text NOT NULL UNIQUE,
    answer text,
    PRIMARY KEY (project_id, assignment_id)
) STRICT;
