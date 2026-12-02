-- Stage 1, part 5, change a: projects in worktrees. A work project has a branch of its own, set at
-- its creation, and a merge target. A repository project is the home of the repository's agent and
-- has neither. A project from before stage 1 has no kind, and works in its folder as before.
ALTER TABLE projects
    ADD COLUMN kind text CHECK (kind IN ('work', 'repository')),
    ADD COLUMN merge_target text CHECK (octet_length(merge_target) BETWEEN 1 AND 255),
    ADD COLUMN archived boolean NOT NULL DEFAULT false,
    ADD COLUMN started_by_agent_id text CHECK (started_by_agent_id <> ''),
    ADD COLUMN plan_goal_id text CHECK (plan_goal_id <> ''),
    ADD CONSTRAINT projects_kind_fields CHECK (
        (kind = 'work' AND merge_target IS NOT NULL AND branch IS NOT NULL)
        OR (kind = 'repository' AND merge_target IS NULL AND plan_goal_id IS NULL)
        OR (kind IS NULL AND merge_target IS NULL AND started_by_agent_id IS NULL AND plan_goal_id IS NULL)
    );

-- A repository has at most one repository project that is not archived.
CREATE UNIQUE INDEX projects_repository_agent
    ON projects (repository_id) WHERE kind = 'repository' AND NOT archived;
