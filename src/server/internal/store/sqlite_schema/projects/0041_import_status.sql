-- The numeric values are ImportStatus. Only an import project exposes these fields.
ALTER TABLE projects ADD COLUMN import_status int NOT NULL DEFAULT 1 CHECK (import_status IN (1,2,3,4));
ALTER TABLE projects ADD COLUMN import_session blob;
ALTER TABLE projects ADD COLUMN import_checked_commit text NOT NULL DEFAULT '';
-- A refreshed baseline can move without changing the worktree's original recovery point.
ALTER TABLE import_options ADD COLUMN baseline_commit text NOT NULL DEFAULT '';
