-- Only a full import started with an explicit destination can deliver automatically.
CREATE TABLE import_github_delivery (
    project_id text PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    repository text NOT NULL,
    base_commit text NOT NULL,
    base_branch text NOT NULL,
    verified_commit text NOT NULL DEFAULT ''
);
