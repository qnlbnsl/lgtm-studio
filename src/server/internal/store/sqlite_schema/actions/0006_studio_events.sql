-- Widen the unnamed check in place so that jobs, steps and retries survive.
PRAGMA writable_schema = ON;
UPDATE sqlite_schema SET sql = replace(sql,
    'CHECK (trigger IN ('''', ''push'', ''pull_request'', ''schedule'', ''nightly''))',
    'CHECK (trigger IN ('''', ''push'', ''pull_request'', ''schedule'', ''nightly'', ''repository_dispatch''))')
WHERE type = 'table' AND name = 'action_runs';
PRAGMA writable_schema = RESET;
ALTER TABLE action_runs ADD COLUMN subscription_id text NOT NULL DEFAULT '';

-- Only reviewed pairs live here. The definitions themselves travel in Git.
CREATE TABLE studio_action_triggers (
    id text PRIMARY KEY,
    repository_id text NOT NULL,
    folder_id text NOT NULL,
    branch text NOT NULL,
    revision text NOT NULL,
    setup_object text NOT NULL,
    event text NOT NULL,
    path text NOT NULL,
    workflow_sha256 text NOT NULL CHECK (length(workflow_sha256) = 64),
    UNIQUE (repository_id, event, path),
    FOREIGN KEY (repository_id, path) REFERENCES action_approvals(repository_id, path) ON DELETE CASCADE
) STRICT;
