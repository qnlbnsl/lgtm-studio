-- A tool call whose whole output lost a piece keeps one note that output is missing.
-- The flag remembers that the note exists, so later pieces of the same call add no other note.
ALTER TABLE thread_output_items ADD COLUMN output_gap boolean NOT NULL DEFAULT false;
