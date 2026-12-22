-- A failed resource blocks capture without changing the process state.
ALTER TABLE import_preview_launches ADD COLUMN failure_reason integer NOT NULL DEFAULT 0;
ALTER TABLE import_preview_launches ADD COLUMN superseded boolean NOT NULL DEFAULT false;
