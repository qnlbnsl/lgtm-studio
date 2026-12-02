-- Stage 1, part 2: the level of a living agent changes through the command SetLevel. The requested
-- level waits here until the command is done, and the command's identifier pairs its settlement
-- with the request. A newer request replaces both, so the settlement of an older command changes
-- nothing.
ALTER TABLE agents
    ADD COLUMN requested_level integer,
    ADD COLUMN level_command_id text;
ALTER TABLE agents ADD CONSTRAINT agents_requested_level CHECK (
    (requested_level IS NULL) = (level_command_id IS NULL)
    AND (requested_level IS NULL OR requested_level BETWEEN 1 AND 5)
    AND (level_command_id IS NULL OR level_command_id <> '')
);

-- Stage 1, part 2: the card of a request that the agent waits on has its place in the thread. Its
-- content comes from the Requests part, so the item holds only the request's identifier.
ALTER TABLE thread_items ADD COLUMN request_id text;
ALTER TABLE thread_items DROP CONSTRAINT thread_items_content;
ALTER TABLE thread_items ADD CONSTRAINT thread_items_content CHECK (
    (kind IN ('user', 'agent') AND text IS NOT NULL
        AND tool_title IS NULL AND tool_status IS NULL AND tool_revision IS NULL
        AND note_kind IS NULL AND note_subject IS NULL AND request_id IS NULL)
    OR (kind = 'tools' AND text IS NULL
        AND tool_title IS NOT NULL AND tool_status IS NOT NULL AND tool_revision IS NOT NULL
        AND note_kind IS NULL AND note_subject IS NULL AND request_id IS NULL)
    OR (kind = 'note' AND text IS NULL
        AND tool_title IS NULL AND tool_status IS NULL AND tool_revision IS NULL
        AND note_kind IS NOT NULL AND request_id IS NULL)
    OR (kind = 'request' AND text IS NULL
        AND tool_title IS NULL AND tool_status IS NULL AND tool_revision IS NULL
        AND note_kind IS NULL AND note_subject IS NULL
        AND request_id IS NOT NULL AND request_id <> '')
);
CREATE UNIQUE INDEX thread_items_request ON thread_items (agent_id, request_id) WHERE request_id IS NOT NULL;
