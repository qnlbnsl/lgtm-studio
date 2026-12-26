-- The guide to the tools of the start, which the runner made and gave to the session after the
-- server's instructions.
ALTER TABLE agent_start_setups ADD COLUMN tool_guide text NOT NULL DEFAULT '';
