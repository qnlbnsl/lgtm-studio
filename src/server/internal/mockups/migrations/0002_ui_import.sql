-- A variant and a screen state share the same capture and check lifecycle.
-- The key includes the state. An empty node_id means inventory only.
CREATE TABLE ui_items (
    repository_id TEXT NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    item_key TEXT NOT NULL,
    cell TEXT NOT NULL,
    source_path TEXT NOT NULL DEFAULT '',
    component_name TEXT NOT NULL DEFAULT '',
    route TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL,
    node_id TEXT NOT NULL DEFAULT '',
    design_path TEXT NOT NULL DEFAULT '',
    snapshot TEXT NOT NULL DEFAULT '',
    capture BYTEA,
    inventory_project TEXT NOT NULL DEFAULT '',
    retired_project TEXT NOT NULL DEFAULT '',
    inventory_team TEXT NOT NULL DEFAULT '',
    checked_digest BYTEA,
    pending_save BYTEA,
    placement_ok BOOLEAN NOT NULL DEFAULT false,
    interaction_ok BOOLEAN NOT NULL DEFAULT false,
    visual_ok BOOLEAN NOT NULL DEFAULT false,
    checked BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (repository_id, item_key),
    CHECK ((source_path <> '' AND component_name <> '' AND route = '') OR
           (source_path <> '' AND component_name = '' AND route <> ''))
);
CREATE INDEX ui_items_by_cell ON ui_items (repository_id, cell);

CREATE TABLE ui_flows (
    repository_id TEXT NOT NULL,
    screen_key TEXT NOT NULL,
    instance_id TEXT NOT NULL,
    destination_key TEXT NOT NULL,
    PRIMARY KEY (repository_id, screen_key, instance_id),
    FOREIGN KEY (repository_id, screen_key) REFERENCES ui_items (repository_id, item_key) ON DELETE CASCADE,
    FOREIGN KEY (repository_id, destination_key) REFERENCES ui_items (repository_id, item_key) ON DELETE CASCADE
);

-- One decision covers all locations with the same paired crops and scores.
CREATE TABLE ui_evidence (
    repository_id TEXT NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    evidence_hash TEXT NOT NULL,
    verdict TEXT NOT NULL CHECK (verdict IN ('review','defect','false_positive','override')),
    reason TEXT NOT NULL DEFAULT '',
    scores TEXT NOT NULL,
    browser_crop BYTEA NOT NULL,
    design_crop BYTEA NOT NULL,
    PRIMARY KEY (repository_id, evidence_hash)
);

CREATE TABLE ui_regions (
    repository_id TEXT NOT NULL,
    item_key TEXT NOT NULL,
    element TEXT NOT NULL,
    x INTEGER NOT NULL,
    y INTEGER NOT NULL,
    width INTEGER NOT NULL,
    height INTEGER NOT NULL,
    evidence_hash TEXT NOT NULL,
    rounds INTEGER NOT NULL DEFAULT 0 CHECK (rounds BETWEEN 0 AND 3),
    PRIMARY KEY (repository_id, item_key, element, x, y, width, height),
    FOREIGN KEY (repository_id, item_key) REFERENCES ui_items (repository_id, item_key) ON DELETE CASCADE,
    FOREIGN KEY (repository_id, evidence_hash) REFERENCES ui_evidence (repository_id, evidence_hash) ON DELETE CASCADE
);
CREATE INDEX ui_regions_by_evidence ON ui_regions (repository_id, evidence_hash);

ALTER TABLE design_file_revisions ADD COLUMN content_digest BYTEA;
ALTER TABLE design_file_revisions ADD COLUMN design_path TEXT NOT NULL DEFAULT '';
CREATE INDEX design_revisions_by_path ON design_file_revisions(repository_id,design_path,revision);
