-- The commit whose source an item was declared from. Empty after a refresh found that the source
-- changed: the earlier drawing stays in the repository, but it counts as no evidence until the item
-- is declared and captured again.
ALTER TABLE ui_items ADD COLUMN source_commit TEXT NOT NULL DEFAULT '';
-- Earlier declarations always read their sources at the commit at which the import started.
UPDATE ui_items SET source_commit = coalesce((SELECT p.import_start_commit FROM projects p WHERE p.id = ui_items.inventory_project), '')
WHERE inventory_project <> '';
-- The agreed screens that a route shows, separated by commas. An earlier declaration names none.
ALTER TABLE ui_items ADD COLUMN screen_ids TEXT NOT NULL DEFAULT '';
