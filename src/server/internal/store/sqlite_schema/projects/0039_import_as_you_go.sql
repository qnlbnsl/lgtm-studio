-- The owner's choice of "As you go" in the Extras step of the Import center, decided on 2026-12-20. The import
-- adds the tests, or the screens, when an agent first runs or changes them, and imports none of them up front.
ALTER TABLE projects ADD COLUMN import_tests_as_you_go INT NOT NULL DEFAULT false CHECK (import_tests_as_you_go IN (0, 1));
ALTER TABLE projects ADD COLUMN import_screens_as_you_go INT NOT NULL DEFAULT false CHECK (import_screens_as_you_go IN (0, 1));
-- An empty value means Finish has not committed a path, cells and baseline suite keys yet.
ALTER TABLE projects ADD COLUMN import_extras TEXT NOT NULL DEFAULT '';
-- The starting scan of the recorded folder, before the owner selects any extras.
ALTER TABLE projects ADD COLUMN import_extras_inventory TEXT NOT NULL DEFAULT '';
