-- The card keeps request_id. Its owner's reply has its own delivery and may wait
-- across a restart before the agent has a start that can receive it.
ALTER TABLE agent_waiting_notices ADD COLUMN answered_request_id text,
    ADD CONSTRAINT agent_waiting_answer CHECK (answered_request_id IS NULL OR
        (answered_request_id <> '' AND origin = 'owner' AND post_id IS NULL));
ALTER TABLE thread_items ADD COLUMN answered_request_id text,
    ADD CONSTRAINT thread_item_answer CHECK (answered_request_id IS NULL OR
        (answered_request_id <> '' AND kind = 'user' AND origin IS NOT DISTINCT FROM 'owner' AND post_id IS NULL));
