-- Work done before recording was switched on never needs a closing report.
ALTER TABLE session_report_settings ADD COLUMN enabled_at timestamptz;
UPDATE session_report_settings SET enabled_at = CURRENT_TIMESTAMP WHERE enabled;

-- The agents with verified work that no closing report answers for yet, and the newest turn of that
-- work. A request for a report takes the work over and removes the row.
CREATE TABLE session_work (
    agent_id text PRIMARY KEY,
    turn bigint NOT NULL
);

-- One row for each request for a closing report, and for each session that closed without one. It
-- holds no text of the session. An open row is asked or interrupted, and an agent has at most one.
-- Only an asked request takes a report. A request of an earlier period of recording is cancelled.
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
CREATE UNIQUE INDEX session_closings_open ON session_closings (agent_id) WHERE state IN ('asked', 'interrupted');
CREATE INDEX session_closings_turn ON session_closings (agent_id, ask_turn);
CREATE INDEX session_closings_unfiled ON session_closings (updated_at DESC) WHERE state NOT IN ('reported', 'no_lesson');

-- The leads that wait for a place on a machine: for the place of one agent, or, with an empty
-- agent, for any place there.
CREATE TABLE session_closing_waits (
    machine_id text NOT NULL,
    agent_id text NOT NULL,
    lead_id text NOT NULL,
    PRIMARY KEY (machine_id, agent_id, lead_id)
);
