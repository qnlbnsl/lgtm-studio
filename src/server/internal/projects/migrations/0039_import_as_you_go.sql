-- A single product settles Products without a question, including on upgrades from an existing discovery table.
ALTER TABLE import_discovery ADD COLUMN IF NOT EXISTS single_product boolean NOT NULL DEFAULT false;

-- The owner's choice of "As you go" in the Extras step of the Import center, decided on 2026-12-20. The import
-- adds the tests, or the screens, when an agent first runs or changes them, and imports none of them up front.
ALTER TABLE projects ADD COLUMN import_tests_as_you_go boolean NOT NULL DEFAULT false;
ALTER TABLE projects ADD COLUMN import_screens_as_you_go boolean NOT NULL DEFAULT false;
-- An empty value means Finish has not committed a path, cells and baseline suite keys yet.
ALTER TABLE projects ADD COLUMN import_extras text NOT NULL DEFAULT '';
-- The starting scan of the recorded folder, before the owner selects any extras.
ALTER TABLE projects ADD COLUMN import_extras_inventory TEXT NOT NULL DEFAULT '';

-- The original scan supplies the screen sources even when Extras captures nothing up front.
ALTER TABLE import_discovery ADD COLUMN screen_paths text NOT NULL DEFAULT '[]';

-- Each first use belongs to the import that enabled it, across all its repository's work projects.
CREATE TABLE import_suite_registrations (
    import_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    suite_key text NOT NULL,
    proposal_id text NOT NULL,
    PRIMARY KEY (import_id, suite_key)
);
CREATE TABLE import_screen_captures (
    import_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    source_paths text NOT NULL,
    entry text NOT NULL,
    state_name text NOT NULL,
    source_commit text NOT NULL,
    jpeg bytea NOT NULL,
    PRIMARY KEY (import_id, entry, state_name)
);
