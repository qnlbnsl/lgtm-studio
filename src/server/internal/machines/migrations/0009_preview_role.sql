ALTER TABLE runner_invitations ADD COLUMN runs_previews boolean NOT NULL DEFAULT false;
ALTER TABLE machines ADD COLUMN runs_previews boolean NOT NULL DEFAULT false;
ALTER TABLE machines DROP CONSTRAINT machines_one_role;
ALTER TABLE machines ADD CONSTRAINT machines_one_role CHECK (runs_agents OR runs_tests OR runs_previews);

-- Only an approved runner has a standing that it could already have applied.
UPDATE machines
SET runs_previews = true,
    state_revision = state_revision + CASE WHEN approval = 'approved' THEN 1 ELSE 0 END
WHERE runs_agents;

UPDATE runner_invitations SET runs_previews = true WHERE state = 'open' AND runs_agents;
