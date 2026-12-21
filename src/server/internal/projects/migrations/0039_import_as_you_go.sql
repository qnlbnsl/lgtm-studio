-- The owner's choice of "As you go" in the Extras step of the Import center, decided on 2026-12-20. The import
-- adds the tests, or the screens, when an agent first runs or changes them, and imports none of them up front.
ALTER TABLE projects ADD COLUMN import_tests_as_you_go boolean NOT NULL DEFAULT false;
ALTER TABLE projects ADD COLUMN import_screens_as_you_go boolean NOT NULL DEFAULT false;
-- The choice for each cell of the Extras step, as a list of component, part and selected.
ALTER TABLE projects ADD COLUMN import_extras text NOT NULL DEFAULT '[]';
