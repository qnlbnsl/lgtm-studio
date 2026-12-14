ALTER TABLE session_reports ADD COLUMN repository_id text NOT NULL DEFAULT '';
ALTER TABLE session_reports ADD COLUMN category text NOT NULL DEFAULT 'workflow';
ALTER TABLE session_reports ADD COLUMN approved boolean NOT NULL DEFAULT false;
ALTER TABLE session_reports ADD COLUMN agent_submitted boolean NOT NULL DEFAULT false;
ALTER TABLE session_reports ADD COLUMN synthesized boolean NOT NULL DEFAULT false;
ALTER TABLE session_reports ADD COLUMN model_pending boolean NOT NULL DEFAULT false;
ALTER TABLE session_report_settings ADD COLUMN review_client_id text NOT NULL DEFAULT '';
ALTER TABLE session_report_settings ADD COLUMN model_review_state text NOT NULL DEFAULT '';
ALTER TABLE session_report_settings ADD COLUMN scoped boolean NOT NULL DEFAULT false;
CREATE INDEX session_report_groups ON session_reports
    (repository_id, approved, category, lower(proposal), review_number DESC, created_at DESC, id DESC)
    WHERE proposal IS NOT NULL;
CREATE INDEX session_report_batch ON session_reports (review_number, repository_id) WHERE model_pending;
