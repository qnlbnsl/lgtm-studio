-- Only the current check can report which frames the preview browser denied.
ALTER TABLE ui_items ADD COLUMN blocked_frames TEXT NOT NULL DEFAULT '';
