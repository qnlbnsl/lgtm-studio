-- A single product settles Products without a question, including on upgrades from an existing discovery table.
ALTER TABLE import_discovery ADD COLUMN single_product INT NOT NULL DEFAULT false CHECK (single_product IN (0, 1));

-- The owner's choice of "As you go" in the Extras step of the Import center, decided on 2026-12-20. The import
-- adds the tests, or the screens, when an agent first runs or changes them, and imports none of them up front.
ALTER TABLE projects ADD COLUMN import_tests_as_you_go INT NOT NULL DEFAULT false CHECK (import_tests_as_you_go IN (0, 1));
ALTER TABLE projects ADD COLUMN import_screens_as_you_go INT NOT NULL DEFAULT false CHECK (import_screens_as_you_go IN (0, 1));
-- An empty value means Finish has not committed a path, cells and baseline suite keys yet.
ALTER TABLE projects ADD COLUMN import_extras TEXT NOT NULL DEFAULT '';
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

-- A new source can share the original image or introduce a different one under the same screen name.
CREATE TABLE import_screen_captures (
    import_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    image_sha256 BLOB NOT NULL,
    jpeg BLOB NOT NULL,
    PRIMARY KEY (import_id, image_sha256)
);
CREATE TABLE import_screen_sources (
    position INTEGER PRIMARY KEY,
    import_id text NOT NULL,
    mapping_sha256 BLOB NOT NULL,
    entry text NOT NULL,
    state_name text NOT NULL,
    page_path text NOT NULL,
    source_path text NOT NULL,
    source_commit text NOT NULL,
    image_sha256 BLOB NOT NULL,
    UNIQUE (import_id, mapping_sha256),
    FOREIGN KEY (import_id, image_sha256) REFERENCES import_screen_captures(import_id, image_sha256)
        ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX import_screen_sources_entry ON import_screen_sources(import_id, entry, position);
