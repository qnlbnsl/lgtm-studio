-- An import project is a project of its own kind, decided by the owner on 2026-12-20. It works like a
-- work project, in a worktree on a branch, and a repository has at most one that is not archived or
-- deleted.
-- SQLite cannot drop an unnamed check, and a table rebuild would cascade through the tables that
-- refer to projects. The two checks are widened in the stored table text instead. Existing rows
-- already satisfy the wider checks.
PRAGMA writable_schema = ON;
UPDATE sqlite_schema SET sql = replace(replace(sql,
    'CHECK (kind IN (''work'', ''repository''))', 'CHECK (kind IN (''work'', ''repository'', ''import''))'),
    '(kind = ''work'' AND merge_target IS NOT NULL', '(kind IN (''work'', ''import'') AND merge_target IS NOT NULL')
WHERE type = 'table' AND name = 'projects';
PRAGMA writable_schema = RESET;
-- An earlier installation can hold several live imports for one repository. The newest one, by its
-- time-ordered identifier, stays live and the others are archived before the index exists.
UPDATE projects SET archived = true
WHERE import_request_id IS NOT NULL AND NOT archived AND NOT deleted
  AND id <> (SELECT max(q.id) FROM projects q
             WHERE q.repository_id = projects.repository_id AND q.import_request_id IS NOT NULL
               AND NOT q.archived AND NOT q.deleted);
UPDATE projects SET kind = 'import' WHERE import_request_id IS NOT NULL;
CREATE UNIQUE INDEX projects_one_import ON projects (repository_id)
    WHERE kind = 'import' AND NOT archived AND NOT deleted;

-- The conversation-based survey no longer exists, so its columns go. A project no longer names a
-- source agent, and a repository's import no longer waits on a proposal.
DROP INDEX projects_one_import_per_source;
ALTER TABLE projects DROP COLUMN import_source_agent_id;
ALTER TABLE repository_imports DROP COLUMN proposal_id;
DROP TABLE import_inventory;
