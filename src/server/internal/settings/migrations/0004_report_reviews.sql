-- A report can commit after the review of a newer report. Keep the review
-- number independent from the time the agent began its transaction.
ALTER TABLE session_report_settings ADD COLUMN review_number bigint NOT NULL DEFAULT 0;
ALTER TABLE session_reports ADD COLUMN review_number bigint NOT NULL DEFAULT 0;
ALTER TABLE session_reports ADD COLUMN suggestion_head boolean NOT NULL DEFAULT false;
CREATE INDEX session_reports_evidence ON session_reports
    (lower(proposal), review_number DESC, created_at DESC, id DESC) WHERE proposal IS NOT NULL;
CREATE INDEX session_reports_suggestions ON session_reports
    (review_number DESC, created_at DESC, id DESC) WHERE suggestion_head;

-- Index one representative of each existing group for the first page load.
UPDATE session_reports SET suggestion_head = true
WHERE id IN (
    SELECT id FROM (
        SELECT id, row_number() OVER (PARTITION BY lower(proposal) ORDER BY created_at DESC, id DESC) AS position
        FROM session_reports WHERE proposal IS NOT NULL
    ) AS grouped WHERE position = 1
);

-- Only a successful turn carries a fingerprint. Repeated successes in the
-- same session never overwrite earlier reports or duplicate the marker.
ALTER TABLE session_reports ADD COLUMN success_session bytea;
CREATE UNIQUE INDEX session_reports_success ON session_reports (success_session);
CREATE INDEX session_reports_review_number ON session_reports (review_number) WHERE proposal IS NOT NULL;
