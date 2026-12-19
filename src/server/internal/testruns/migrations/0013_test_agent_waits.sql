-- Import projects already route their proposals through the import lead.
CREATE TABLE test_agent_waits (
    agent_id text PRIMARY KEY REFERENCES agents(id) ON DELETE CASCADE,
    proposal_id text NOT NULL REFERENCES test_proposals(id) ON DELETE CASCADE
);
