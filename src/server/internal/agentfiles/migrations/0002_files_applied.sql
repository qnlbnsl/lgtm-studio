-- Only a matching start report confirms delivery of the current managed files.
ALTER TABLE agent_start_setups ADD COLUMN files_applied boolean NOT NULL DEFAULT false;
