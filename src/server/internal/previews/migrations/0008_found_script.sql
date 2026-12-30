-- Only adopted commands can prepare a discovered package. A copied repository
-- command has an empty digest. A manual definition or an import has none.
ALTER TABLE previews ADD COLUMN found_script text;
