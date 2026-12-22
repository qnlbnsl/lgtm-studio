-- Stage 1, part 3, sprint A: the Board part. A project's sprints, their tasks, the history of each
-- task, and the outputs that the moves of a sprint carried.
--
-- The parts migrate in the order of their names, so these tables name the records of the Projects,
-- Agents and Workflow parts by identifier only, without a foreign key.

CREATE TABLE sprints (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    -- The repository of the project, kept so that the Board of a repository finds its sprints.
    repository_id text NOT NULL,
    number integer NOT NULL,
    name text NOT NULL,
    goal text NOT NULL,
    epic text,
    priority integer NOT NULL,
    phase_id text NOT NULL,
    lane integer NOT NULL,
    rank bigint NOT NULL,
    depends_on text[] NOT NULL,
    plan text NOT NULL,
    plan_path text,
    -- The SHA-256 of the copy of the workflow in workflow_copies that the sprint keeps.
    workflow_sha256 bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    phase_entered_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    -- The number of the sprint's newest task.
    last_task_number integer NOT NULL DEFAULT 0,
    CONSTRAINT sprints_number UNIQUE (project_id, number),
    CONSTRAINT sprints_fields CHECK (
        number > 0 AND last_task_number >= 0
        AND octet_length(name) BETWEEN 1 AND 256
        AND octet_length(goal) BETWEEN 1 AND 4096
        AND (epic IS NULL OR octet_length(epic) <= 128)
        AND priority BETWEEN 1 AND 3
        AND lane BETWEEN 1 AND 4
        AND octet_length(phase_id) BETWEEN 1 AND 64
        AND cardinality(depends_on) <= 32
        AND octet_length(plan) <= 32768
        AND (plan_path IS NULL OR octet_length(plan_path) BETWEEN 1 AND 1024)
        AND octet_length(workflow_sha256) = 32
    )
);

CREATE INDEX sprints_repository ON sprints (repository_id, id);

-- An output that a move of a sprint carried. Outputs are numbered within their sprint.
CREATE TABLE sprint_outputs (
    sprint_id text NOT NULL REFERENCES sprints (id) ON DELETE CASCADE,
    number integer NOT NULL,
    phase_id text NOT NULL,
    text text NOT NULL,
    url text,
    at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    by_owner boolean NOT NULL,
    PRIMARY KEY (sprint_id, number),
    CONSTRAINT sprint_outputs_fields CHECK (
        number > 0 AND octet_length(text) <= CASE WHEN phase_id = 'inventory' THEN 8192 ELSE 4096 END
        AND (url IS NULL OR octet_length(url) BETWEEN 1 AND 2048)
    )
);

CREATE TABLE tasks (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    sprint_id text NOT NULL REFERENCES sprints (id) ON DELETE CASCADE,
    number integer NOT NULL,
    title text NOT NULL,
    brief text NOT NULL,
    kind integer NOT NULL,
    files text[] NOT NULL,
    depends_on text[] NOT NULL,
    done_when text NOT NULL,
    points integer NOT NULL,
    complexity integer NOT NULL,
    plan_section text,
    state text NOT NULL,
    -- The agent that holds the task while it is claimed, in review or blocked.
    holder_agent_id text,
    outcome integer,
    summary text NOT NULL DEFAULT '',
    commit text,
    files_changed text[] NOT NULL DEFAULT '{}',
    handoff_note text NOT NULL DEFAULT '',
    added_by_owner boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    -- The number of the task's newest event.
    last_event_number integer NOT NULL DEFAULT 0,
    CONSTRAINT tasks_number UNIQUE (sprint_id, number),
    CONSTRAINT tasks_state CHECK (state IN ('queued', 'claimed', 'review', 'blocked', 'done', 'dropped')),
    CONSTRAINT tasks_holder CHECK ((state IN ('claimed', 'review', 'blocked')) = (holder_agent_id IS NOT NULL)),
    CONSTRAINT tasks_fields CHECK (
        number > 0 AND last_event_number >= 0
        AND octet_length(title) BETWEEN 1 AND 256
        AND octet_length(brief) BETWEEN 1 AND 16384
        AND kind BETWEEN 1 AND 4
        AND cardinality(files) <= 64
        AND cardinality(depends_on) <= 32
        AND octet_length(done_when) <= 4096
        AND points BETWEEN 0 AND 100
        AND complexity BETWEEN 0 AND 3
        AND (plan_section IS NULL OR octet_length(plan_section) <= 256)
        AND (outcome IS NULL OR outcome BETWEEN 1 AND 3)
        AND octet_length(summary) <= 20480
        AND (commit IS NULL OR commit ~ '^([0-9a-f]{40}|[0-9a-f]{64})$')
        AND cardinality(files_changed) <= 256
        AND octet_length(handoff_note) <= 4096
    )
);

CREATE INDEX tasks_project ON tasks (project_id, created_at, id);
CREATE INDEX tasks_holder ON tasks (holder_agent_id) WHERE holder_agent_id IS NOT NULL;
-- A worker holds at most one claimed task at a time.
CREATE UNIQUE INDEX tasks_one_claim ON tasks (holder_agent_id) WHERE state = 'claimed';

-- The history of a task. The server keeps the newest 128 events of each task.
CREATE TABLE task_events (
    task_id text NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    number integer NOT NULL,
    at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    kind integer NOT NULL,
    agent_id text,
    by_owner boolean NOT NULL,
    harness text NOT NULL DEFAULT '',
    model_id text NOT NULL DEFAULT '',
    effort_id text NOT NULL DEFAULT '',
    outcome integer,
    commit text,
    note text NOT NULL DEFAULT '',
    PRIMARY KEY (task_id, number),
    CONSTRAINT task_events_fields CHECK (
        number > 0 AND kind BETWEEN 1 AND 8
        AND (outcome IS NULL OR outcome BETWEEN 1 AND 3)
        AND octet_length(note) <= 1024
    )
);
