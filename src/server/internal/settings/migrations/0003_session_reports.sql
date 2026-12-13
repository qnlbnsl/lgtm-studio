-- Recording and daily review require separate choices by the owner.
CREATE TABLE session_report_settings (
    id integer PRIMARY KEY CHECK (id = 1),
    enabled boolean NOT NULL,
    automatic_review boolean NOT NULL,
    last_review_at timestamptz
);
INSERT INTO session_report_settings (id, enabled, automatic_review) VALUES (1, false, false);

-- Keep evidence on the report itself. Deleting the last source also removes the proposal.
CREATE TABLE session_reports (
    id text PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    agent_id text NOT NULL,
    project_id text NOT NULL,
    outcome text NOT NULL,
    what_went_wrong text NOT NULL,
    prevention text NOT NULL,
    improvement text NOT NULL,
    automatic boolean NOT NULL,
    proposal text,
    reviewed boolean NOT NULL DEFAULT false
);
CREATE INDEX session_reports_recent ON session_reports (created_at DESC, id DESC);
CREATE INDEX session_reports_pending ON session_reports (id) WHERE NOT reviewed;
