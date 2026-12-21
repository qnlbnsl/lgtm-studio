-- The numeric values are ImportStatus. Only an import project exposes these fields.
ALTER TABLE projects ADD COLUMN import_status smallint NOT NULL DEFAULT 1 CHECK (import_status IN (1,2,3,4));
ALTER TABLE projects ADD COLUMN import_session bytea;
ALTER TABLE projects ADD COLUMN import_checked_commit text NOT NULL DEFAULT '';
-- A refreshed baseline can move without changing the worktree's original recovery point.
ALTER TABLE import_options ADD COLUMN baseline_commit text NOT NULL DEFAULT '';
-- The last verified setup can be replaced on the next refresh.
ALTER TABLE import_options ADD COLUMN verified_source text NOT NULL DEFAULT '';
-- Complete imports keep their reports and release the repository.
DROP INDEX projects_one_import;
CREATE UNIQUE INDEX projects_one_import ON projects (repository_id)
    WHERE kind = 'import' AND NOT archived AND NOT deleted AND import_status <> 2;
