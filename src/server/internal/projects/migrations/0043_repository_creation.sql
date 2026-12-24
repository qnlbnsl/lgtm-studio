-- A reviewed creation keeps one operation and receipt across all its commands.
ALTER TABLE folder_operations ADD COLUMN creation_plan bytea;
ALTER TABLE folder_operations ADD COLUMN creation_probe boolean NOT NULL DEFAULT false;
ALTER TABLE folder_operations ADD COLUMN creation_time bigint NOT NULL DEFAULT 0;
ALTER TABLE folder_operations ADD COLUMN creation_remote bigint NOT NULL DEFAULT 0;
ALTER TABLE folder_operations ADD COLUMN creation_workspace boolean NOT NULL DEFAULT false;
