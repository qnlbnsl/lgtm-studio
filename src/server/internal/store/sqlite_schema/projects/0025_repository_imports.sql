CREATE TABLE repository_imports (
    repository_id text PRIMARY KEY REFERENCES repositories(id) ON DELETE CASCADE,
    folder_id text NOT NULL REFERENCES repository_folders(id) ON DELETE CASCADE,
    state text NOT NULL CHECK (state IN ('importing','committed','ready')),
    commit_id text NOT NULL DEFAULT ''
);
