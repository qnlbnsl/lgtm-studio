-- An older machine may still publish legacy merge branches.
ALTER TABLE link_commands ADD COLUMN requires_git_remote boolean NOT NULL DEFAULT false;
CREATE INDEX link_commands_git_remote_pending ON link_commands (machine_id, seq)
WHERE requires_git_remote AND outcome IS NULL AND staged_outcome IS NULL;
