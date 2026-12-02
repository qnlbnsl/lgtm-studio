-- Stage 1, part 5: the lead of a work project works in a worktree of its own, on the project's
-- branch, so a lead may have a branch, and its start reports the worktree's path. The repository
-- agent starts projects, so a lead may name the agent that started it. A worker still names the
-- lead that started it, and only a worker has a task.
ALTER TABLE agents DROP CONSTRAINT agents_worker;

ALTER TABLE agents ADD CONSTRAINT agents_worker CHECK (
    (role = 'lead' OR started_by_agent_id IS NOT NULL)
    AND (role = 'lead') = (task IS NULL)
    AND (worktree_path IS NULL OR branch IS NOT NULL)
    AND (branch IS NULL OR octet_length(branch) BETWEEN 1 AND 255)
    AND (worktree_path IS NULL OR octet_length(worktree_path) BETWEEN 1 AND 8192)
    AND (last_answer_turn IS NULL OR last_answer_turn BETWEEN 1 AND last_turn)
);
