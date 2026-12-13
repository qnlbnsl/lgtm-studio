-- A chat has an independent session. Its parent shares a checkout and a permission
-- ceiling with it, but does not own its messages or assign it a task.
ALTER TABLE agents ADD COLUMN chat_id text;
ALTER TABLE agents ADD COLUMN chat_idle_since timestamptz;
ALTER TABLE agents ADD COLUMN chat_retired boolean NOT NULL DEFAULT false;
ALTER TABLE agents ADD COLUMN chat_opening text;
CREATE UNIQUE INDEX agents_chat ON agents (chat_id) WHERE chat_id IS NOT NULL;

ALTER TABLE agents DROP CONSTRAINT agents_role;
ALTER TABLE agents DROP CONSTRAINT agents_worker;
ALTER TABLE agents ADD CONSTRAINT agents_role CHECK (
    role IN ('lead', 'team_lead', 'builder', 'test_writer', 'reviewer',
             'repository_chat', 'project_chat', 'global_chat')
    AND (chat_id IS NOT NULL) = (role IN ('repository_chat', 'project_chat', 'global_chat'))
    AND (chat_id IS NULL OR (branch IS NULL AND task IS NULL))
    AND (role <> 'global_chat' OR (project_id = '' AND started_by_agent_id IS NULL
        AND permission_level = 1 AND requested_level IS NULL AND checkout_folder_id IS NULL))
);
ALTER TABLE agents ADD CONSTRAINT agents_worker CHECK (
    (role IN ('lead', 'global_chat') OR started_by_agent_id IS NOT NULL)
    AND (role = 'lead' OR chat_id IS NOT NULL) = (task IS NULL)
    AND (worktree_path IS NULL OR branch IS NOT NULL)
    AND (branch IS NULL OR octet_length(branch) BETWEEN 1 AND 255)
    AND (worktree_path IS NULL OR octet_length(worktree_path) BETWEEN 1 AND 8192)
    AND (last_answer_turn IS NULL OR last_answer_turn BETWEEN 1 AND last_item_number)
);
