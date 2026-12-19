-- A description may follow a file that was renamed with an edit, or a route whose address changed
-- under the same handler. The parity work of 2026-12-18 keeps such a description, and marks it
-- for a new look, so that the agent checks it on the next run. The mark stays until the agent
-- describes the item again.
ALTER TABLE architecture_descriptions ADD COLUMN review boolean NOT NULL DEFAULT false;
