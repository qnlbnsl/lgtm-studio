ALTER TABLE projects ADD COLUMN import_scope_ready int NOT NULL DEFAULT false CHECK (import_scope_ready IN (0,1));

CREATE TABLE import_design_checkouts (
    project_id text NOT NULL PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    revision int NOT NULL CHECK (revision > 0),
    checkout_path text NOT NULL
);
