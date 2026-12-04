CREATE TABLE workflow_folder (
    id boolean PRIMARY KEY CHECK (id),
    folder text NOT NULL CHECK (folder <> ''),
    initial_folder text NOT NULL
);

-- Service overrides selected in settings keep their version history per folder.
-- The original configured folder keeps its existing empty key.
ALTER TABLE workflow_overrides DROP CONSTRAINT workflow_overrides_check;
ALTER TABLE workflow_overrides ADD CONSTRAINT workflow_overrides_repository_key
    CHECK (scope <> 'repository' OR repository_id <> '');
