-- The conversation of the dedicated Architecture agent belongs to one repository and is shown
-- only on the Architecture page (decision of 2026-12-15). It is a global chat with this mark.
-- It leaves with its repository.
ALTER TABLE chats ADD COLUMN architecture_repository_id text REFERENCES repositories (id) ON DELETE CASCADE
    CHECK (architecture_repository_id IS NULL OR (scope = 'global' AND skills_level = '' AND pull_review = ''));
CREATE INDEX chats_architecture ON chats (architecture_repository_id) WHERE architecture_repository_id IS NOT NULL;
