-- A Skills chat keeps a read-only global session. Its level only groups its history.
ALTER TABLE chats ADD COLUMN skills_level text NOT NULL DEFAULT '' CHECK (skills_level = '' OR scope = 'global');
