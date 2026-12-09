-- A clone does not need an agent, as the owner decided on 2026-12-07. A set-up without an agent
-- stores no harness, model, effort or level, and the person starts the repository's agent later.
ALTER TABLE repository_setups
    ALTER COLUMN harness DROP NOT NULL,
    ALTER COLUMN permission_level DROP NOT NULL,
    ADD CONSTRAINT repository_setups_agent_choice CHECK (
        (harness IS NULL) = (permission_level IS NULL)
        AND (harness IS NOT NULL OR (model_id IS NULL AND effort_id IS NULL)));
