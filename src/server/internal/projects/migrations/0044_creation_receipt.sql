-- A retry has its own command outcome. Keep the saved folder independently.
ALTER TABLE folder_operations ADD COLUMN creation_saved bytea;
ALTER TABLE folder_operations ADD COLUMN creation_has_folder boolean NOT NULL DEFAULT false;
ALTER TABLE folder_operations ADD COLUMN creation_host_state text NOT NULL DEFAULT '';

-- Keep confirmed creations when upgrading a machine with a refused publication.
UPDATE folder_operations SET creation_saved=reply, creation_has_folder=true
WHERE kind='create' AND state='succeeded' AND creation_plan IS NOT NULL
  AND NOT creation_probe AND creation_remote>0;
