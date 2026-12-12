-- A larger machine may now hold up to 8,192 starts in its inventory.
-- Keep existing owner overrides, including a null for the client's own limit.
ALTER TABLE machines
    DROP CONSTRAINT machines_owner_agent_limit_check,
    ADD CONSTRAINT machines_owner_agent_limit_check CHECK (owner_agent_limit BETWEEN 1 AND 8192);
