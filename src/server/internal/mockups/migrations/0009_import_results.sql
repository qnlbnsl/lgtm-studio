-- A drawing can outlive its supporting sources.
ALTER TABLE design_file_revisions ADD COLUMN outdated boolean NOT NULL DEFAULT false;

-- Only the most recently verified import can supply a result outside the opened branch.
CREATE TABLE verified_import_results (
    repository_id text PRIMARY KEY REFERENCES repositories(id) ON DELETE CASCADE,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    commit_id text NOT NULL,
    applied boolean NOT NULL DEFAULT false
);

-- A dependency can change without a new setup file. Keep the trigger approval
-- bound to the file itself, independently of which previews still match.
ALTER TABLE repository_imports ADD COLUMN setup_stale_assets text NOT NULL DEFAULT '';
