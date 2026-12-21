-- An import project is a project of its own kind, decided by the owner on 2026-12-20. It works like a
-- work project, in a worktree on a branch, and a repository has at most one that is not archived or
-- deleted.
ALTER TABLE projects DROP CONSTRAINT projects_kind_fields;
ALTER TABLE projects DROP CONSTRAINT projects_kind_check;
UPDATE projects SET kind = 'import' WHERE import_request_id IS NOT NULL;
ALTER TABLE projects ADD CONSTRAINT projects_kind_check CHECK (kind IN ('work', 'repository', 'import'));
ALTER TABLE projects ADD CONSTRAINT projects_kind_fields CHECK (
    (kind IN ('work', 'import') AND merge_target IS NOT NULL AND branch IS NOT NULL)
    OR (kind = 'repository' AND merge_target IS NULL AND plan_goal_id IS NULL)
    OR (kind IS NULL AND merge_target IS NULL AND started_by_agent_id IS NULL AND plan_goal_id IS NULL)
);
CREATE UNIQUE INDEX projects_one_import ON projects (repository_id)
    WHERE kind = 'import' AND NOT archived AND NOT deleted;
