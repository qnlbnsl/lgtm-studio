-- Only the builder and the task that started this private preview may use it.
-- A builder can hold at most one private preview.
ALTER TABLE import_preview_launches ADD COLUMN builder_assignment text;
CREATE UNIQUE INDEX import_preview_builder ON import_preview_launches(agent_id)
    WHERE builder_assignment IS NOT NULL;
