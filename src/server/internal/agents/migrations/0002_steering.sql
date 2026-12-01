-- Sprint 6 steering: a message to a working agent joins the active turn as a user item.
-- Only the user item that began a turn carries the generated user turn from now on.
ALTER TABLE agents DROP CONSTRAINT agents_active_user_turn;
ALTER TABLE thread_items DROP CONSTRAINT thread_items_user_turn;
ALTER TABLE thread_items DROP CONSTRAINT thread_items_user_number;
ALTER TABLE thread_items DROP COLUMN user_turn;
ALTER TABLE thread_items ADD COLUMN user_turn bigint
    GENERATED ALWAYS AS (CASE WHEN kind = 'user' AND turn = number THEN turn END) STORED;
ALTER TABLE thread_items ADD CONSTRAINT thread_items_user_turn UNIQUE (agent_id, user_turn);
ALTER TABLE agents ADD CONSTRAINT agents_active_user_turn
    FOREIGN KEY (id, active_turn) REFERENCES thread_items (agent_id, user_turn)
    DEFERRABLE INITIALLY DEFERRED;

-- A user item records who sent it, how it reached the agent and the start it was sent to.
-- An absent origin of a user item means the owner, and an absent delivery means sent.
ALTER TABLE thread_items
    ADD COLUMN origin text,
    ADD COLUMN origin_agent_id text,
    ADD COLUMN delivery text,
    ADD COLUMN start_id text;
ALTER TABLE thread_items ADD CONSTRAINT thread_items_message CHECK (
    (kind = 'user' OR (origin IS NULL AND origin_agent_id IS NULL AND delivery IS NULL AND start_id IS NULL))
    AND (origin IS NULL OR origin IN ('owner', 'lgtm_studio', 'agent', 'notice'))
    AND (delivery IS NULL OR delivery IN ('sent', 'steered', 'began_turn', 'not_delivered'))
    AND (coalesce(origin IN ('agent', 'notice'), false) = (origin_agent_id IS NOT NULL))
);

-- A message sent with Steer waits here until MessageDelivered or the command's outcome settles it.
CREATE TABLE agent_waiting_messages (
    agent_id text NOT NULL,
    item bigint NOT NULL,
    start_id text NOT NULL,
    PRIMARY KEY (agent_id, item),
    FOREIGN KEY (agent_id, item) REFERENCES thread_items (agent_id, number)
);
CREATE INDEX agent_waiting_messages_start ON agent_waiting_messages (agent_id, start_id, item);

-- A deferred Steer outcome keeps the number of its message in the turn column.
ALTER TABLE agent_deferred_settlements DROP CONSTRAINT agent_deferred_settlements_turn;
ALTER TABLE agent_deferred_settlements ADD CONSTRAINT agent_deferred_settlements_turn CHECK (
    (kind = 'start_agent' AND turn IS NULL)
    OR (kind IN ('prompt', 'cancel_turn', 'steer') AND turn IS NOT NULL AND turn > 0)
);
