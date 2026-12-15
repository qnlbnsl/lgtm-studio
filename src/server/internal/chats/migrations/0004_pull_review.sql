-- A pinned pull review is a tool-free conversation. Its label grants no permissions.
ALTER TABLE chats ADD COLUMN pull_review text NOT NULL DEFAULT '' CHECK (pull_review = '' OR (scope = 'global' AND skills_level = ''));
