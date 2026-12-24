-- A lead asks for a reviewer of the author's vendor for the review task of task_id.
ALTER TABLE requests ADD COLUMN same_vendor_review boolean NOT NULL DEFAULT false;
