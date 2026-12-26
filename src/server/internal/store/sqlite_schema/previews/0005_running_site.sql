ALTER TABLE previews RENAME COLUMN command TO old_command;
ALTER TABLE previews ADD COLUMN command TEXT NOT NULL DEFAULT '' CHECK (octet_length(command) <= 1024);
UPDATE previews SET command = old_command;
ALTER TABLE previews DROP COLUMN old_command;
