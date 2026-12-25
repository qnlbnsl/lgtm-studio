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

-- The run in which an agent asked for a test run or an action run, with the version of its profile then. The
-- agent can get another run before that work ends, and the work still ends with the run that it belongs to. An
-- empty step is work of an agent that has no step above it, and no run is work of an agent without one. The run
-- is lost when an earlier server took the work and nothing says for certain which run it was for.
CREATE TABLE workflow_work (
    resource text NOT NULL CHECK (resource IN ('test', 'action')),
    holder text NOT NULL,
    run_id text REFERENCES workflow_runs (id) ON DELETE CASCADE,
    step_id text NOT NULL,
    attempt integer NOT NULL,
    profile_id text NOT NULL,
    profile_scope text NOT NULL,
    profile_repository_id text NOT NULL,
    profile_version integer NOT NULL,
    lost boolean NOT NULL DEFAULT false,
    PRIMARY KEY (resource, holder)
);

-- What the terminal of a finished agent held when its runner refused the stop, and when that was. The text is
-- empty when no refusal is in force.
ALTER TABLE workflow_assignments ADD COLUMN stop_refused text NOT NULL DEFAULT '';
ALTER TABLE workflow_assignments ADD COLUMN stop_refused_at timestamptz;
