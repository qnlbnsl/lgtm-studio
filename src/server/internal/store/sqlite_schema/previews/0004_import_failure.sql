ALTER TABLE import_preview_launches ADD COLUMN failure_reason INT NOT NULL DEFAULT 0;
ALTER TABLE import_preview_launches ADD COLUMN superseded INT NOT NULL DEFAULT 0;
