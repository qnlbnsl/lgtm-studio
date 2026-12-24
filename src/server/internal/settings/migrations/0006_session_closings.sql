-- Work done before recording was switched on never needs a closing report.
ALTER TABLE session_report_settings ADD COLUMN enabled_at timestamptz;
UPDATE session_report_settings SET enabled_at = CURRENT_TIMESTAMP WHERE enabled;

-- One row for each stretch of an agent's work, from its earlier report to its closing report. It
-- holds no text of the session. An open row is asked, waiting or interrupted. Every other state
-- settles the stretch.
CREATE TABLE session_closings (
    agent_id text NOT NULL,
    -- The stretch begins after this turn, and through_turn is its last turn.
    from_turn bigint NOT NULL,
    through_turn bigint NOT NULL,
    project_id text NOT NULL,
    repository_id text NOT NULL,
    state text NOT NULL CHECK (state IN ('asked', 'waiting', 'interrupted', 'reported', 'no_lesson', 'missing', 'unavailable')),
    reason text NOT NULL DEFAULT '',
    -- The turn of the newest request for the report, and how many requests were made.
    ask_turn bigint NOT NULL DEFAULT 0,
    attempts integer NOT NULL DEFAULT 0,
    retry_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (agent_id, from_turn)
);
CREATE INDEX session_closings_unfiled ON session_closings (updated_at DESC) WHERE state NOT IN ('reported', 'no_lesson');
