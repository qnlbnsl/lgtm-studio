-- Sprint 7: a lead starts workers in its own project, so a project holds one lead and any number
-- of workers. Every agent has a role. A worker names the lead that started it and its task, and it
-- may have a branch, whose worktree's resolved path its start reports.
ALTER TABLE agents DROP CONSTRAINT agents_project_id_key;

ALTER TABLE agents
    ADD COLUMN role text NOT NULL DEFAULT 'lead',
    ADD COLUMN started_by_agent_id text REFERENCES agents (id),
    ADD COLUMN task text,
    ADD COLUMN branch text,
    ADD COLUMN worktree_path text,
    -- The last turn that ended as finished. Its answer is the agent's last answer.
    ADD COLUMN last_answer_turn bigint;

ALTER TABLE agents ADD CONSTRAINT agents_role CHECK (
    role IN ('lead', 'builder', 'test_writer', 'reviewer')
);
ALTER TABLE agents ADD CONSTRAINT agents_worker CHECK (
    (role = 'lead') = (started_by_agent_id IS NULL)
    AND (role = 'lead') = (task IS NULL)
    AND (role <> 'lead' OR branch IS NULL)
    AND (worktree_path IS NULL OR branch IS NOT NULL)
    AND (branch IS NULL OR octet_length(branch) BETWEEN 1 AND 255)
    AND (worktree_path IS NULL OR octet_length(worktree_path) BETWEEN 1 AND 8192)
    AND (last_answer_turn IS NULL OR last_answer_turn BETWEEN 1 AND last_turn)
);

-- A project has exactly one lead, and the names of its agents differ.
CREATE UNIQUE INDEX agents_project_lead ON agents (project_id) WHERE role = 'lead';
CREATE UNIQUE INDEX agents_project_name ON agents (project_id, name);
CREATE INDEX agents_started_by ON agents (started_by_agent_id, id) WHERE started_by_agent_id IS NOT NULL;
