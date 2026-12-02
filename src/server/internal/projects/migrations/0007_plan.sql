-- Stage 1, part 5, change d: the plan of a repository. A line is open or done, and a work project
-- may carry a line. The line shows the newest project that carries it.
CREATE TABLE plan_goals (
    id text PRIMARY KEY,
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    -- The order of the plan: a new line goes to the end.
    position bigint GENERATED ALWAYS AS IDENTITY,
    title text NOT NULL CHECK (octet_length(title) BETWEEN 1 AND 256),
    state text NOT NULL CHECK (state IN ('open', 'done')),
    note text CHECK (octet_length(note) BETWEEN 1 AND 512),
    updated_at timestamptz NOT NULL,
    -- A project names a line together with its own repository, so a line of another repository
    -- cannot be linked.
    CONSTRAINT plan_goals_repository_line UNIQUE (repository_id, id)
);

CREATE INDEX plan_goals_order ON plan_goals (repository_id, position);

-- No line existed before this change, so a stored link names nothing.
UPDATE projects SET plan_goal_id = NULL WHERE plan_goal_id IS NOT NULL;

ALTER TABLE projects
    ADD CONSTRAINT projects_plan_goal FOREIGN KEY (repository_id, plan_goal_id)
        REFERENCES plan_goals (repository_id, id) ON DELETE SET NULL (plan_goal_id);

CREATE INDEX projects_plan_goal ON projects (plan_goal_id) WHERE plan_goal_id IS NOT NULL;
