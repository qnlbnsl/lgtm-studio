-- The commit whose sources a managed launch had to contain. An earlier launch has none, so its
-- application counts as evidence only after another start.
ALTER TABLE import_preview_launches ADD COLUMN source_commit TEXT NOT NULL DEFAULT '';
