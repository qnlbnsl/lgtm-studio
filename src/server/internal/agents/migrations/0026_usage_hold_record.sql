-- Issue 134, review round 1: the hold of an idle agent follows the account that its start recorded.
-- usage_hold_start_id and usage_hold_until keep the last known end of the hold of that start, so
-- that a replaced or removed account row does not release its queue before the reset. A new start
-- clears nothing here; the hold names the start it belongs to.
ALTER TABLE agents
    ADD COLUMN usage_hold_start_id text,
    ADD COLUMN usage_hold_until timestamptz,
    ADD CONSTRAINT agents_usage_hold CHECK ((usage_hold_start_id IS NULL) = (usage_hold_until IS NULL));
