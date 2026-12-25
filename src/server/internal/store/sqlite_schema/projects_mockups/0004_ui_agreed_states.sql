-- The agreed states that a state of a route shows under another name, as a JSON array of the
-- screen's identifier, a slash and the state's name. Empty for a state that shows none.
ALTER TABLE ui_items ADD COLUMN agreed_states TEXT NOT NULL DEFAULT '';
