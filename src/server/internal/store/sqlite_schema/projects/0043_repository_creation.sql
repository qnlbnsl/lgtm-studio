-- A reviewed creation keeps one operation and receipt across all its commands.
ALTER TABLE folder_operations ADD COLUMN creation_plan blob;
ALTER TABLE folder_operations ADD COLUMN creation_probe int NOT NULL DEFAULT false;
ALTER TABLE folder_operations ADD COLUMN creation_time integer NOT NULL DEFAULT 0;
ALTER TABLE folder_operations ADD COLUMN creation_remote integer NOT NULL DEFAULT 0;
ALTER TABLE folder_operations ADD COLUMN creation_workspace int NOT NULL DEFAULT false;
