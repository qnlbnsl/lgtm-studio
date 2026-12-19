-- Retain the original scope even after the team is replaced.
-- Existing launches with no provable assignment remain private to their owner.
ALTER TABLE import_preview_launches ADD COLUMN sprint_id text;
