-- A later stop of an idle reviewer must not invalidate a completed answer.
ALTER TABLE import_review_workers ADD COLUMN stopped boolean NOT NULL DEFAULT false;
ALTER TABLE import_review_workers ADD COLUMN retry_requested boolean NOT NULL DEFAULT false;
