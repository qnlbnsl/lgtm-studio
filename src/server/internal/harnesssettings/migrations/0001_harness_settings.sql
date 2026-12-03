-- Stage 2, part 10. Store the owner's harness settings and each level's model rows.
CREATE TABLE harness_settings (
    id smallint PRIMARY KEY CHECK (id = 1),
    settings bytea NOT NULL DEFAULT '\x'
);
INSERT INTO harness_settings (id) VALUES (1);

CREATE TABLE harness_model_scopes (
    scope text PRIMARY KEY,
    project_id text GENERATED ALWAYS AS (nullif(scope, '')) STORED REFERENCES projects (id) ON DELETE CASCADE,
    revision bigint NOT NULL DEFAULT 0 CHECK (revision >= 0),
    rows bytea NOT NULL DEFAULT '\x'
);
INSERT INTO harness_model_scopes (scope) VALUES ('');
