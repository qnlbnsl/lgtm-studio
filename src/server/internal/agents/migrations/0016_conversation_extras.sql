-- Stage 2, part 8, extras of a conversation.

-- A change of model and effort of a living agent waits here until the command SetChoices settles.
-- The command's identifier pairs its settlement with the request. It is absent while the request
-- waits for the end of the agent's turn, because a choice applies from the next turn. A newer
-- request replaces the values and the identifier, so the settlement of an older command does not
-- settle the newer request.
ALTER TABLE agents
    ADD COLUMN requested_model_id text,
    ADD COLUMN requested_effort_id text,
    ADD COLUMN choices_command_id text;
ALTER TABLE agents ADD CONSTRAINT agents_requested_choices CHECK (
    (requested_model_id IS NOT NULL OR (requested_effort_id IS NULL AND choices_command_id IS NULL))
    AND (requested_model_id IS NULL OR requested_model_id <> '')
    AND (requested_effort_id IS NULL OR requested_effort_id <> '')
    AND (choices_command_id IS NULL OR choices_command_id <> '')
);

-- An agent whose start ends keeps a waiting choice for its next start, as a waiting level does.
-- Every write that ends a start sets the state, so the rule holds for each of them in one place.
CREATE FUNCTION agents_store_requested_choices() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.model_id := NEW.requested_model_id;
    NEW.effort_id := NEW.requested_effort_id;
    NEW.requested_model_id := NULL;
    NEW.requested_effort_id := NULL;
    NEW.choices_command_id := NULL;
    RETURN NEW;
END
$$;
CREATE TRIGGER agents_store_requested_choices BEFORE UPDATE OF state ON agents
    FOR EACH ROW WHEN (NEW.state IN ('failed', 'stopped') AND NEW.requested_model_id IS NOT NULL)
    EXECUTE FUNCTION agents_store_requested_choices();

-- The newest reading of the agent's context window. The event number orders the readings, so a
-- replayed report that is older than the stored one changes nothing.
ALTER TABLE agents
    ADD COLUMN context_used_tokens bigint,
    ADD COLUMN context_window_tokens bigint,
    ADD COLUMN context_observed_at timestamptz,
    ADD COLUMN context_event_number bigint;
ALTER TABLE agents ADD CONSTRAINT agents_context CHECK (
    (context_window_tokens IS NULL) = (context_used_tokens IS NULL)
    AND (context_window_tokens IS NULL) = (context_observed_at IS NULL)
    AND (context_window_tokens IS NULL) = (context_event_number IS NULL)
    AND (context_window_tokens IS NULL OR context_window_tokens BETWEEN 1 AND 10000000)
    AND (context_used_tokens IS NULL OR context_used_tokens BETWEEN 0 AND 10000000)
    AND (context_event_number IS NULL OR context_event_number > 0)
);

-- A compaction by hand begins a turn with the note "Compaction requested." (note kind 26,
-- THREAD_NOTE_KIND_COMPACTION_REQUESTED), so that note opens its turn as a user item opens a turn
-- of a message.
ALTER TABLE agents DROP CONSTRAINT agents_active_user_turn;
ALTER TABLE thread_items DROP CONSTRAINT thread_items_user_turn;
ALTER TABLE thread_items DROP COLUMN user_turn;
ALTER TABLE thread_items ADD COLUMN user_turn bigint
    GENERATED ALWAYS AS (CASE WHEN (kind = 'user' OR (kind = 'note' AND note_kind = 26)) AND turn = number THEN turn END) STORED;
ALTER TABLE thread_items ADD CONSTRAINT thread_items_user_turn UNIQUE (agent_id, user_turn);
ALTER TABLE agents ADD CONSTRAINT agents_active_user_turn
    FOREIGN KEY (id, active_turn) REFERENCES thread_items (agent_id, user_turn)
    DEFERRABLE INITIALLY DEFERRED;
