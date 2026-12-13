-- The retired chat remains the source of historical model decisions.
ALTER TABLE agents ADD COLUMN promotion_source_agent_id text;
ALTER TABLE agents ADD COLUMN promotion_source_last_item bigint;
