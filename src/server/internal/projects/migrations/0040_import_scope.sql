ALTER TABLE projects ADD COLUMN import_scope_ready boolean NOT NULL DEFAULT false;

-- The repository keeps the committed drawing after the import worktree is gone.
-- Only the worktree that registered the current revision can edit it during import.
CREATE TABLE import_design_checkouts (
    project_id text PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    revision bigint NOT NULL CHECK (revision > 0),
    checkout_path text NOT NULL
);
