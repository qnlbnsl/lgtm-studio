-- Send now can run a higher-numbered thread item before an earlier waiting item.
ALTER TABLE agents DROP CONSTRAINT agents_worker, DROP CONSTRAINT agents_stalled_turn;

ALTER TABLE agents ADD CONSTRAINT agents_worker CHECK (
    (role = 'lead' OR started_by_agent_id IS NOT NULL)
    AND (role = 'lead') = (task IS NULL)
    AND (worktree_path IS NULL OR branch IS NOT NULL)
    AND (branch IS NULL OR octet_length(branch) BETWEEN 1 AND 255)
    AND (worktree_path IS NULL OR octet_length(worktree_path) BETWEEN 1 AND 8192)
    AND (last_answer_turn IS NULL OR last_answer_turn BETWEEN 1 AND last_item_number)
), ADD CONSTRAINT agents_stalled_turn CHECK (
    stalled_turn IS NULL OR stalled_turn BETWEEN 1 AND last_item_number
);

-- An offered prompt owns its message until the runner reports delivery.
ALTER TABLE agent_waiting_messages ADD COLUMN dispatched boolean NOT NULL DEFAULT false;
