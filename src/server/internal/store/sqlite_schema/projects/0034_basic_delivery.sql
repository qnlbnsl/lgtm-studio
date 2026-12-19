ALTER TABLE import_github_delivery ADD COLUMN previous_basic text NOT NULL DEFAULT '';

CREATE TABLE basic_import_delivery (
    repository_id text PRIMARY KEY REFERENCES repository_imports(repository_id) ON DELETE CASCADE,
    destination text NOT NULL,
    base_branch text NOT NULL,
    base_commit text NOT NULL,
    local_commit text NOT NULL,
    remote_commit text NOT NULL DEFAULT '',
    command_id text NOT NULL UNIQUE,
    state text NOT NULL CHECK(state IN ('pushing','blocked','published','manual','merging','merged')),
    problem text NOT NULL DEFAULT ''
);
