-- The copies of workflows that sprints keep. A sprint stores the SHA-256 of the copy of its
-- project's effective workflow at the moment it was planned, and many sprints share one copy.
-- A copy is never changed, so a later change of a workflow file reaches only later sprints.
CREATE TABLE workflow_copies (
    sha256 bytea PRIMARY KEY CHECK (octet_length(sha256) = 32),
    body bytea NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 196608),
    kept_at timestamptz NOT NULL DEFAULT now()
);
