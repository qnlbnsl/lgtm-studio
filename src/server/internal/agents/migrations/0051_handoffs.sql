-- The last handoff that the owner requested from each agent, and the agent's answer. A saved
-- handoff names the turn that saved it, so that a later turn makes it outdated without a write.
CREATE TABLE agent_handoffs (
    agent_id text PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE,
    request_id text NOT NULL,
    item bigint NOT NULL,
    text text,
    saved_turn bigint,
    CONSTRAINT agent_handoffs_saved CHECK ((text IS NULL) = (saved_turn IS NULL))
);
