-- Work done before recording was switched on never needs a closing report.
ALTER TABLE session_report_settings ADD COLUMN enabled_at timestamptz;
UPDATE session_report_settings SET enabled_at = CURRENT_TIMESTAMP WHERE enabled;

-- One row for each stretch of an agent's work, from its earlier report to its closing report. It
-- holds no text of the session. An open row is asked or interrupted. Every other state settles the
-- stretch. A cancelled row only remembers which turn was the request, after recording was switched
-- off.
CREATE TABLE session_closings (
    agent_id text NOT NULL,
    -- The stretch begins after this turn, and through_turn is its last turn.
    from_turn bigint NOT NULL,
    through_turn bigint NOT NULL,
    project_id text NOT NULL,
    repository_id text NOT NULL,
    state text NOT NULL CHECK (state IN ('asked', 'interrupted', 'reported', 'no_lesson', 'missing', 'unavailable', 'cancelled')),
    reason text NOT NULL DEFAULT '',
    -- The turn of the newest request for the report, and how many requests were made.
    ask_turn bigint NOT NULL DEFAULT 0,
    attempts integer NOT NULL DEFAULT 0,
    -- When Studio stops waiting for the turn of the request, or ends the turn of a cancelled one.
    deadline timestamptz,
    -- True when the agent stops after its request. A lead whose work is done stays idle instead.
    closes boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (agent_id, from_turn)
);
CREATE INDEX session_closings_unfiled ON session_closings (updated_at DESC) WHERE state NOT IN ('reported', 'no_lesson');

-- The leads that wait for the place of an agent whose session is closing.
CREATE TABLE session_closing_waits (
    agent_id text NOT NULL,
    lead_id text NOT NULL,
    PRIMARY KEY (agent_id, lead_id)
);
