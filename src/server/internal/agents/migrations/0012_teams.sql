-- Stage 1, part 3, sprint B: a team lead is a new role. Only a project lead starts one, for a
-- sprint, and the team lead starts workers of its own. It is stored with the role team_lead, the
-- project lead as the agent that started it, its first message as its task, and the branch of its
-- worktree. The record of its team belongs to the Board part.
ALTER TABLE agents DROP CONSTRAINT agents_role;
ALTER TABLE agents ADD CONSTRAINT agents_role CHECK (
    role IN ('lead', 'team_lead', 'builder', 'test_writer', 'reviewer')
);
