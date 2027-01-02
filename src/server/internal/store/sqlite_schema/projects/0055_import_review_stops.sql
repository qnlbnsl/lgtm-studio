-- A later stop of an idle reviewer must not invalidate a completed answer.
ALTER TABLE import_review_workers ADD COLUMN stopped INTEGER NOT NULL DEFAULT 0 CHECK (stopped IN (0,1));
ALTER TABLE import_review_workers ADD COLUMN retry_requested INTEGER NOT NULL DEFAULT 0 CHECK (retry_requested IN (0,1));
