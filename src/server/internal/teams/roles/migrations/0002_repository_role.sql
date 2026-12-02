-- Stage 1, part 5: the agent of a repository composes the instructions of its own role, 6 in the
-- public enum AgentRole. A resume composes the stored role again.
ALTER TABLE role_instructions DROP CONSTRAINT role_instructions_role_check;
ALTER TABLE role_instructions ADD CONSTRAINT role_instructions_role_check CHECK (role BETWEEN 1 AND 4 OR role = 6);
