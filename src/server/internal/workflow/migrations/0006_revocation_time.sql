-- When the owner revoked the version. A run that began after that has nothing from it.
ALTER TABLE definitions ADD COLUMN revoked_at timestamptz;
-- Nothing says when an earlier revocation was. It ended every open run below the runs that keep the version, so
-- a run below that is open now began after it. Without such a run the time is that of this step, so what the
-- runs below left behind has no authority any more.
UPDATE definitions SET revoked_at = coalesce((WITH RECURSIVE line (began, id) AS (
        SELECT r.started_at, r.parent_run_id FROM workflow_runs r WHERE r.state = 'open' AND r.parent_run_id IS NOT NULL
        UNION ALL SELECT line.began, r.parent_run_id FROM line JOIN workflow_runs r ON r.id = line.id WHERE r.parent_run_id IS NOT NULL
    ) SELECT min(line.began) FROM line JOIN workflow_run_agents p ON p.run_id = line.id
    WHERE definitions.kind = 'agent' AND p.profile_scope = definitions.scope AND p.profile_repository_id = definitions.repository_id
        AND p.profile_id = definitions.id AND p.profile_version = definitions.version), current_timestamp)
WHERE state = 'revoked';
