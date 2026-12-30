-- The interface paths on Now that an agent declared with nothing to draw, with the reason and the
-- commit whose source it read. The review of the sprint checks the declaration. A refresh that
-- changes the path removes it.
CREATE TABLE import_empty_cells (
    project_id TEXT NOT NULL,
    cell TEXT NOT NULL,
    sprint_id TEXT NOT NULL REFERENCES sprints (id) ON DELETE CASCADE,
    source_commit TEXT NOT NULL,
    reason TEXT NOT NULL CHECK (reason <> ''),
    PRIMARY KEY (project_id, cell)
) STRICT;
CREATE INDEX import_empty_cells_by_sprint ON import_empty_cells (sprint_id);
