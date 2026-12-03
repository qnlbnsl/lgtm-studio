-- Stage 2, part 9, sprint F: the runs of GitHub Actions files on the machines, and what the server
-- keeps to start runs on their triggers. The logs stay on the machines.

-- A run of one action file. A run of a project works in its lead's worktree, and a run of a
-- repository in its main checkout. The state is the number of lgtm.v1.RunState: 1 queued,
-- 2 running, then 3 passed, 4 failed, 5 cancelled or 6 errored. A queued run is sent to its
-- machine when no other run of the machine is sent and open.
CREATE TABLE action_runs (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$'),
    project_id text CHECK (project_id <> ''),
    repository_id text NOT NULL CHECK (repository_id <> ''),
    path text NOT NULL CHECK (octet_length(path) BETWEEN 1 AND 512),
    name text NOT NULL CHECK (octet_length(name) <= 512),
    commit text NOT NULL CHECK (commit ~ '^([0-9a-f]{40}|[0-9a-f]{64})$'),
    branch text NOT NULL CHECK (octet_length(branch) <= 255),
    machine_id text NOT NULL CHECK (machine_id <> ''),
    checkout_path text NOT NULL CHECK (checkout_path <> ''),
    -- The number of lgtm.v1.ActionRole: 0 none, 1 the check, 2 the full run.
    role smallint NOT NULL DEFAULT 0 CHECK (role BETWEEN 0 AND 2),
    -- Who started the run: the owner, an agent with run_action, or LGTM Studio on a trigger.
    starter text NOT NULL CHECK (starter IN ('owner', 'agent', 'trigger')),
    starter_agent_id text,
    -- The trigger of a run that LGTM Studio started: push, pull_request, schedule or nightly.
    trigger text NOT NULL DEFAULT '' CHECK (trigger IN ('', 'push', 'pull_request', 'schedule', 'nightly')),
    state smallint NOT NULL DEFAULT 1 CHECK (state BETWEEN 1 AND 6),
    -- True after RunAction was stored for the machine.
    sent boolean NOT NULL DEFAULT false,
    -- True after CancelActionRun was stored for the machine.
    cancel_sent boolean NOT NULL DEFAULT false,
    reason text NOT NULL DEFAULT '' CHECK (octet_length(reason) <= 512),
    -- The encoded lgtm.v1.TestCounts of an ended run that reported tests.
    tests bytea,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    started_at timestamptz,
    ended_at timestamptz,
    -- True while the end of the run waits to reach the agent that started it, or the lead of a
    -- nightly run.
    notice_pending boolean NOT NULL DEFAULT false,
    CONSTRAINT action_runs_starter CHECK ((starter = 'agent') = (starter_agent_id IS NOT NULL)),
    CONSTRAINT action_runs_trigger CHECK ((starter = 'trigger') = (trigger <> '')),
    CONSTRAINT action_runs_ended CHECK ((state >= 3) = (ended_at IS NOT NULL))
);

CREATE INDEX action_runs_project ON action_runs (project_id, created_at DESC, id DESC) WHERE project_id IS NOT NULL;
CREATE INDEX action_runs_repository ON action_runs (repository_id, created_at DESC, id DESC) WHERE project_id IS NULL;
CREATE INDEX action_runs_open ON action_runs (machine_id, created_at, id) WHERE state <= 2;
CREATE INDEX action_runs_notice ON action_runs (ended_at, id) WHERE notice_pending;

-- The jobs of a run, in the order of the plan that the machine reported when the run started.
CREATE TABLE action_run_jobs (
    run_id text NOT NULL REFERENCES action_runs (id) ON DELETE CASCADE,
    job integer NOT NULL CHECK (job BETWEEN 0 AND 63),
    id text NOT NULL CHECK (octet_length(id) <= 512),
    name text NOT NULL CHECK (octet_length(name) <= 512),
    PRIMARY KEY (run_id, job)
);

-- The steps of a job, in order. The state is a number of lgtm.v1.RunState.
CREATE TABLE action_run_steps (
    run_id text NOT NULL,
    job integer NOT NULL,
    step integer NOT NULL CHECK (step BETWEEN 0 AND 63),
    name text NOT NULL CHECK (octet_length(name) <= 512),
    state smallint NOT NULL DEFAULT 1 CHECK (state BETWEEN 1 AND 7),
    exit_code integer,
    started_at timestamptz,
    ended_at timestamptz,
    PRIMARY KEY (run_id, job, step),
    FOREIGN KEY (run_id, job) REFERENCES action_run_jobs (run_id, job) ON DELETE CASCADE
);

-- The action files of a place as its checkout last listed them: the scope is project:<id> or
-- repository:<id>. The triggers of a file start runs.
CREATE TABLE action_files (
    scope text NOT NULL CHECK (scope <> ''),
    path text NOT NULL CHECK (octet_length(path) BETWEEN 1 AND 512),
    name text NOT NULL CHECK (octet_length(name) <= 512),
    trigger_lines text[] NOT NULL CHECK (cardinality(trigger_lines) <= 32),
    PRIMARY KEY (scope, path)
);
CREATE TABLE action_listings (
    scope text PRIMARY KEY CHECK (scope <> ''),
    listed_at timestamptz NOT NULL
);

-- Each trigger that the server handled, so that it starts its runs once: a merge, a merge that
-- waits, a minute of a schedule, or a night of a project.
CREATE TABLE action_triggers (
    key text PRIMARY KEY CHECK (octet_length(key) BETWEEN 1 AND 1024),
    handled_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
