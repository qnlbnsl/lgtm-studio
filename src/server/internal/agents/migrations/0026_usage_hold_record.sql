-- Issue 134, review rounds 1 and 2: the hold of an idle agent has one source of truth, the deadline
-- recorded for the agent's bound account. usage_hold_account_id names that account and
-- usage_hold_until is its deadline, so that a replaced or missing account row does not release the
-- queue before the reset, and a new start on the same account keeps the hold.
ALTER TABLE agents
    ADD COLUMN usage_hold_account_id text,
    ADD COLUMN usage_hold_until timestamptz,
    ADD CONSTRAINT agents_usage_hold CHECK ((usage_hold_account_id IS NULL) = (usage_hold_until IS NULL));

-- Issue 194, review round 2: a message that a resume sends again carries the server's line of a
-- possible repeat on top of the size limit of a message, as one input. 32768 bytes of the message
-- and 128 bytes of the server's own text.
ALTER TABLE agent_waiting_notices
    DROP CONSTRAINT agent_waiting_notices_text,
    ADD CONSTRAINT agent_waiting_notices_text CHECK (octet_length(text) BETWEEN 1 AND 32896);
