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
