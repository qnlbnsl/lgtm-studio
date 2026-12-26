-- The interface cell on Now that a managed launch runs. The owner's permission covers only such cells.
ALTER TABLE import_preview_launches ADD COLUMN component text NOT NULL DEFAULT '';
