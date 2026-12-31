ALTER TABLE machines ADD COLUMN resource_usage text NOT NULL DEFAULT 'balanced'
    CHECK (resource_usage IN ('low','balanced','high','maximum'));

-- Machines now report their own operational ceiling. A changed revision
-- replaces any standing that still carries the previous owner override.
UPDATE machines SET owner_agent_limit = NULL, state_revision = state_revision + 1
WHERE owner_agent_limit IS NOT NULL;
