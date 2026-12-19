-- Rebuild to enforce the project key and flag types for existing installations.
ALTER TABLE import_options RENAME TO prior_import_options;
-- Keep installation decisions out of the checkout and scope each baseline to its project.
CREATE TABLE import_options (
    project_id text PRIMARY KEY NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    parts text NOT NULL DEFAULT '',
    previous_source text NOT NULL DEFAULT '',
    test_definition text NOT NULL DEFAULT '',
    test_preset int CHECK (test_preset IN (0,1)) NOT NULL DEFAULT false,
    prior_definition text NOT NULL DEFAULT '',
    testing text NOT NULL DEFAULT '' CHECK (testing IN ('','discover','configure','baseline')),
    setup_policy text NOT NULL DEFAULT '',
    run_id text NOT NULL DEFAULT '',
    promoted int CHECK (promoted IN (0,1)) NOT NULL DEFAULT false
);
INSERT INTO import_options SELECT * FROM prior_import_options;
DROP TABLE prior_import_options;
ALTER TABLE import_options ADD COLUMN failed_baseline_commit text NOT NULL DEFAULT '';
ALTER TABLE import_options ADD COLUMN baseline_deferred int NOT NULL DEFAULT false CHECK (baseline_deferred IN (0,1));

-- SQLite text primary keys need an explicit constraint, including on upgrades.
ALTER TABLE import_local_delivery RENAME TO old_import_local_delivery;
CREATE TABLE import_local_delivery (
    project_id text PRIMARY KEY NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    base_commit text NOT NULL,
    base_branch text NOT NULL,
    delivered_commit text NOT NULL DEFAULT ''
);
INSERT INTO import_local_delivery SELECT * FROM old_import_local_delivery;
DROP TABLE old_import_local_delivery;
ALTER TABLE import_github_delivery RENAME TO old_import_github_delivery;
CREATE TABLE import_github_delivery (
    project_id text PRIMARY KEY NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    repository text NOT NULL,
    base_commit text NOT NULL,
    base_branch text NOT NULL,
    verified_commit text NOT NULL DEFAULT '',
    previous_basic text NOT NULL DEFAULT ''
);
INSERT INTO import_github_delivery SELECT * FROM old_import_github_delivery;
DROP TABLE old_import_github_delivery;
ALTER TABLE basic_import_delivery RENAME TO old_basic_import_delivery;
CREATE TABLE basic_import_delivery (
    repository_id text PRIMARY KEY NOT NULL REFERENCES repository_imports(repository_id) ON DELETE CASCADE,
    destination text NOT NULL,
    base_branch text NOT NULL,
    base_commit text NOT NULL,
    local_commit text NOT NULL,
    remote_commit text NOT NULL DEFAULT '',
    command_id text NOT NULL UNIQUE,
    state text NOT NULL CHECK(state IN ('pushing','blocked','published','manual','merging','merged')),
    problem text NOT NULL DEFAULT ''
);
INSERT INTO basic_import_delivery SELECT * FROM old_basic_import_delivery;
DROP TABLE old_basic_import_delivery;
