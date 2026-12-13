ALTER TABLE review_rounds ADD COLUMN author_assignment_id TEXT;
ALTER TABLE review_rounds ADD COLUMN plan_bytes INT CHECK (plan_bytes >= 0);
INSERT INTO review_modes VALUES (3);

-- Refresh the next action on existing plan reviews between rounds. Leave
-- active rounds, stuck statements and owner decisions in place.
WITH latest AS (
    SELECT r.series_id, r.number
    FROM review_rounds r
    JOIN review_series s ON s.id = r.series_id
    WHERE s.kind = 1 AND s.state IN (1, 4) AND r.closed_at IS NOT NULL
      AND r.number = (SELECT max(number) FROM review_rounds WHERE series_id = r.series_id)
)
UPDATE review_series AS s
SET state = CASE
    WHEN NOT EXISTS (
        SELECT 1 FROM review_findings f
        WHERE f.series_id = l.series_id AND f.round = l.number
          AND f.repeats_finding_id IS NULL AND f.settled = 3
    ) THEN 2
    WHEN l.number >= 2 AND NOT EXISTS (
        SELECT 1 FROM review_approvals a
        WHERE a.series_id = l.series_id AND a.round = l.number + 1
    ) THEN 4
    ELSE s.state
END
FROM latest l
WHERE s.id = l.series_id;
