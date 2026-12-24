-- Work done before recording was switched on never needs a closing report.
ALTER TABLE session_report_settings ADD COLUMN enabled_at timestamptz;
UPDATE session_report_settings SET enabled_at = CURRENT_TIMESTAMP WHERE enabled;

-- One record for each assignment of a worker, and for each stretch of work of another agent.
CREATE TABLE session_work (
    id text PRIMARY KEY,
    agent_id text NOT NULL,
    -- The task on the board or the step of the workflow, or empty for work without one.
    name text NOT NULL DEFAULT '',
    -- The attempt of a workflow's step, or empty for work outside a step.
    step text NOT NULL DEFAULT '',
    -- The first turn of the work. Until then it owes nothing.
    first_turn bigint,
    -- The request in session_closings that covers the work, and so its report or its reason. It is
    -- empty while the work waits for a request.
    closing_id text NOT NULL DEFAULT ''
);
CREATE INDEX session_work_agent ON session_work (agent_id, closing_id);
CREATE INDEX session_work_closing ON session_work (closing_id) WHERE closing_id <> '';

-- One row for each request for a closing report, and for each session that closed without one. It
-- holds no text of the session. An open row is asked or interrupted. An agent has at most one asked
-- row, and only that takes a report, whose identifier is the one of the row. A request of an earlier
-- period of recording is cancelled.
CREATE TABLE session_closings (
    id text PRIMARY KEY,
    agent_id text NOT NULL,
    project_id text NOT NULL,
    repository_id text NOT NULL,
    state text NOT NULL CHECK (state IN ('asked', 'interrupted', 'reported', 'no_lesson', 'missing', 'unavailable', 'cancelled')),
    reason text NOT NULL DEFAULT '',
    -- The turn of the newest prompt of the request, and how many prompts were sent.
    ask_turn bigint NOT NULL DEFAULT 0,
    attempts integer NOT NULL DEFAULT 0,
    -- When Studio ends the turn of the request. It is set until that turn has ended, whatever the
    -- state is.
    deadline timestamptz,
    -- True when the agent stops after its request. A lead whose work is done stays idle instead.
    closes boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX session_closings_open ON session_closings (agent_id) WHERE state = 'asked';
CREATE INDEX session_closings_turn ON session_closings (agent_id, ask_turn);
CREATE INDEX session_closings_unfiled ON session_closings (updated_at DESC) WHERE state NOT IN ('reported', 'no_lesson');

-- The leads that wait for a place on a machine: until one agent there has ended, or, with an empty
-- agent, until the machine may run another agent.
CREATE TABLE session_closing_waits (
    machine_id text NOT NULL,
    agent_id text NOT NULL,
    lead_id text NOT NULL,
    PRIMARY KEY (machine_id, agent_id, lead_id)
);
