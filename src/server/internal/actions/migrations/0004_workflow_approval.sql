-- One approval per repository path. Existing listings do not grant approval.
CREATE TABLE action_approvals (
    repository_id text NOT NULL,
    path text NOT NULL,
    workflow_sha256 text NOT NULL CHECK (length(workflow_sha256) = 64),
    PRIMARY KEY (repository_id, path)
);

-- The queue and retries keep the digest that the owner approved at submission.
ALTER TABLE action_runs ADD COLUMN workflow_sha256 text NOT NULL DEFAULT '';
