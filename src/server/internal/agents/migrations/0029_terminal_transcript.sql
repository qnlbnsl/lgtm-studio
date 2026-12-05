-- A prompt that the owner typed at the terminal has a keeper identifier before the server
-- allocates its thread item number.
ALTER TABLE thread_items ADD COLUMN terminal_turn_id text
    CHECK (terminal_turn_id IS NULL OR (kind = 'user' AND number = turn AND origin = 'owner'));
CREATE UNIQUE INDEX thread_items_terminal_turn
    ON thread_items (agent_id, start_id, terminal_turn_id)
    WHERE terminal_turn_id IS NOT NULL;
