-- A retry replaces only this requester's wait for the same workflow.
CREATE TABLE action_agent_waits (
    agent_id text NOT NULL,
    repository_id text NOT NULL,
    path text NOT NULL,
    workflow_sha256 text NOT NULL,
    PRIMARY KEY (agent_id, repository_id, path)
);
