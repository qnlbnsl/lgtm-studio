-- Keep installation decisions out of the checkout and scope each baseline to its project.
CREATE TABLE import_options (
    project_id text PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    parts text NOT NULL DEFAULT '',
    previous_source text NOT NULL DEFAULT '',
    test_definition text NOT NULL DEFAULT '',
    test_preset boolean NOT NULL DEFAULT false,
    prior_definition text NOT NULL DEFAULT '',
    testing text NOT NULL DEFAULT '' CHECK (testing IN ('','discover','configure','baseline')),
    setup_policy text NOT NULL DEFAULT '',
    run_id text NOT NULL DEFAULT '',
    promoted boolean NOT NULL DEFAULT false
);
