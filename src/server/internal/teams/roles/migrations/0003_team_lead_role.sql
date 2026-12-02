-- Stage 1, part 3, sprint B: a team lead composes the instructions of its own role, 5 in the public
-- enum AgentRole. A resume composes the stored role again.
ALTER TABLE role_instructions DROP CONSTRAINT role_instructions_role_check;
ALTER TABLE role_instructions ADD CONSTRAINT role_instructions_role_check CHECK (role BETWEEN 1 AND 6);
