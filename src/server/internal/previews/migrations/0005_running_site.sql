ALTER TABLE previews ALTER COLUMN command SET DEFAULT '';
ALTER TABLE previews DROP CONSTRAINT previews_command_check;
ALTER TABLE previews ADD CONSTRAINT previews_command_check CHECK (octet_length(command) <= 1024);
