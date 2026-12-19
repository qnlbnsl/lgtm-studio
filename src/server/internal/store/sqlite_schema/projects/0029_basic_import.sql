-- An empty commit with a basic base identifies a resumable setup operation.
ALTER TABLE repository_imports ADD COLUMN basic_base text NOT NULL DEFAULT '';
ALTER TABLE repository_imports ADD COLUMN basic_branch text NOT NULL DEFAULT '';

-- A first launch can fail before the client creates a worktree.
ALTER TABLE projects ADD COLUMN import_start_commit text;
