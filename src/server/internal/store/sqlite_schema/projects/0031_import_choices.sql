CREATE TABLE import_choices (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    kind text NOT NULL,
    request_id text NOT NULL UNIQUE,
    PRIMARY KEY (project_id, kind)
);
