ALTER TABLE runner_invitations ADD COLUMN runs_previews boolean NOT NULL DEFAULT false;
ALTER TABLE machines ADD COLUMN runs_previews boolean NOT NULL DEFAULT false;
ALTER TABLE machines DROP CONSTRAINT machines_one_role;
ALTER TABLE machines ADD CONSTRAINT machines_one_role CHECK (runs_agents OR runs_tests OR runs_previews);
