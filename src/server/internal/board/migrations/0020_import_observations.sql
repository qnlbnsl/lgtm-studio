-- Only server-side review browser observations count for this submission.
CREATE TABLE import_preview_observations (
    sprint_id text NOT NULL,
    submission integer NOT NULL,
    scope_sha256 bytea NOT NULL,
    revision integer NOT NULL,
    target text NOT NULL,
    state_name text NOT NULL,
    viewport text NOT NULL,
    worker_id text NOT NULL,
    observation_sha256 bytea NOT NULL,
    action_sha256 bytea NOT NULL,
    outcome text NOT NULL,
    PRIMARY KEY (sprint_id, submission, scope_sha256, revision, target, state_name, viewport, action_sha256),
    FOREIGN KEY (sprint_id, submission) REFERENCES sprint_outputs(sprint_id, number) ON DELETE CASCADE
);
ALTER TABLE import_reviews ADD COLUMN browser_blocked integer NOT NULL DEFAULT 0;
ALTER TABLE sprints ADD COLUMN repair_after_task integer NOT NULL DEFAULT 0;
CREATE TABLE import_browser_waits (
    sprint_id text NOT NULL PRIMARY KEY REFERENCES sprints(id) ON DELETE CASCADE,
    submission integer NOT NULL,
    attempts integer NOT NULL,
    waiting integer NOT NULL
);
