-- Only the server's isolated browser records the paths and object names it read.
ALTER TABLE import_preview_observations ADD COLUMN input_files bytea;
ALTER TABLE import_preview_observations ADD COLUMN styled bigint NOT NULL DEFAULT 0;

-- Keep one previously accepted set per sprint, independent of the pending submission.
CREATE TABLE import_preview_passes (
    sprint_id text PRIMARY KEY REFERENCES sprints(id) ON DELETE CASCADE,
    evidence bytea NOT NULL,
    matched_revision bigint,
    matched_indices bytea
);
