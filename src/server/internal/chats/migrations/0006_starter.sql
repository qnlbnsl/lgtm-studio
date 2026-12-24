-- Only a starter conversation has a proposal. Both storage modes use text.
ALTER TABLE chats ADD COLUMN starter_files text;
