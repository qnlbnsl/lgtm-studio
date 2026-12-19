-- Only invitations that explicitly named a local fast-forward opt in.
CREATE TABLE import_local_delivery (
    project_id text PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    base_commit text NOT NULL,
    base_branch text NOT NULL,
    delivered_commit text NOT NULL DEFAULT ''
);
