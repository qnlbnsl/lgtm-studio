-- The interface paths on Now that an agent declared with nothing to draw, with the reason and the
-- commit whose source it read. The review of the sprint checks the declaration. A refresh that
-- changes the path removes it.
CREATE TABLE import_empty_cells (
    project_id text NOT NULL,
    cell text NOT NULL,
    sprint_id text NOT NULL REFERENCES sprints (id) ON DELETE CASCADE,
    source_commit text NOT NULL,
    reason text NOT NULL CHECK (reason <> ''),
    PRIMARY KEY (project_id, cell)
);
CREATE INDEX import_empty_cells_by_sprint ON import_empty_cells (sprint_id);
