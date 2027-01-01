-- Keep the bounded runner evidence separate from screenshots and fonts.
ALTER TABLE ui_items ADD COLUMN observations BYTEA;
ALTER TABLE ui_items ADD COLUMN definition_keys BYTEA;
ALTER TABLE ui_items ADD COLUMN catalog BYTEA;
ALTER TABLE ui_items ADD COLUMN capture_script BYTEA;
ALTER TABLE ui_items ADD COLUMN composition BYTEA;
ALTER TABLE ui_items ADD COLUMN blocked_composition BYTEA;

-- An opaque runner key is a reason to recheck an item, never a placement.
CREATE TABLE ui_observation_keys (
    repository_id TEXT NOT NULL,
    item_key TEXT NOT NULL,
    observation_key TEXT NOT NULL,
    PRIMARY KEY (repository_id, item_key, observation_key),
    FOREIGN KEY (repository_id,item_key) REFERENCES ui_items(repository_id,item_key) ON DELETE CASCADE
);
CREATE INDEX ui_observation_lookup ON ui_observation_keys(repository_id,observation_key);
