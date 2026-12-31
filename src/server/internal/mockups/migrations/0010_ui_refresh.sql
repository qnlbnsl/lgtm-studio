-- A released capture is a baseline for comparing a fresh capture.
-- Only the current capture and checks count towards delivery.
ALTER TABLE ui_items ADD COLUMN prior_capture BYTEA;
ALTER TABLE ui_items ADD COLUMN prior_checked BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE ui_items ADD COLUMN prior_source_commit TEXT NOT NULL DEFAULT '';
ALTER TABLE ui_items ADD COLUMN prior_digest BYTEA;

-- Keep the original source of a retained capture and the revision to
-- which the completed comparison permits the evidence to carry.
ALTER TABLE ui_items ADD COLUMN verified_through TEXT NOT NULL DEFAULT '';
