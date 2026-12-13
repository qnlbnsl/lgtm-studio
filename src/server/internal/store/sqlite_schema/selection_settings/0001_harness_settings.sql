CREATE TABLE harness_settings (
    id INT PRIMARY KEY CHECK (id = 1),
    settings BLOB NOT NULL DEFAULT X''
) STRICT;

CREATE TABLE harness_model_scopes (
    scope TEXT PRIMARY KEY,
    project_id TEXT GENERATED ALWAYS AS (nullif(scope, '')) STORED REFERENCES projects (id) ON DELETE CASCADE,
    revision INT NOT NULL DEFAULT 0 CHECK (revision >= 0),
    rows BLOB NOT NULL DEFAULT X''
) STRICT;

INSERT INTO harness_settings (id) VALUES (1);

INSERT INTO harness_model_scopes (scope) VALUES ('');
