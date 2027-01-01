-- What a check saw: the page, its masters and its link destinations in the
-- rendered drawing. It carries the check across a design edit of other pages.
-- An empty value has no evidence, so such a check never survives an edit.
ALTER TABLE ui_items ADD COLUMN checked_proof TEXT NOT NULL DEFAULT '';
