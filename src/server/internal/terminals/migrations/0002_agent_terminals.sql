ALTER TABLE terminals
    ADD COLUMN agent_id text,
    ADD COLUMN owner_revision bigint NOT NULL DEFAULT 0,
    ADD CHECK (agent_id IS NULL OR (checkout_kind = 'agent' AND checkout_id = agent_id)),
    ADD CHECK (owner_revision = 0 OR agent_id IS NOT NULL);
