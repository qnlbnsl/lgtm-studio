ALTER TABLE agents DROP CONSTRAINT agents_role;
ALTER TABLE agents ADD CONSTRAINT agents_role CHECK (
    role IN ('lead', 'team_lead', 'explorer', 'builder', 'test_writer', 'reviewer',
             'repository_chat', 'project_chat', 'global_chat')
    AND (chat_id IS NOT NULL) = (role IN ('repository_chat', 'project_chat', 'global_chat'))
    AND (chat_id IS NULL OR (branch IS NULL AND task IS NULL))
    AND (role <> 'explorer' OR (branch IS NULL AND permission_level = 1
        AND (requested_level IS NULL OR requested_level = 1)))
    AND (role <> 'global_chat' OR (project_id = '' AND started_by_agent_id IS NULL
        AND permission_level = 1 AND requested_level IS NULL AND checkout_folder_id IS NULL))
);
