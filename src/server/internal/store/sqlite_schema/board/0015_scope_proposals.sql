ALTER TABLE end_result_statements ADD COLUMN proposed INT NOT NULL DEFAULT false CHECK (proposed IN (0, 1));
ALTER TABLE end_result_statements ADD COLUMN failure_prevented TEXT NOT NULL DEFAULT '';
ALTER TABLE end_result_statements ADD COLUMN owner_work TEXT NOT NULL DEFAULT '';
ALTER TABLE end_result_statements ADD COLUMN can_defer INT CHECK (can_defer IN (0, 1));
ALTER TABLE end_result_statements ADD COLUMN pending INT NOT NULL DEFAULT false CHECK (pending IN (0, 1));
ALTER TABLE end_result_statements ADD COLUMN dropped_by_owner INT NOT NULL DEFAULT false
    CHECK (dropped_by_owner IN (0, 1))
    CONSTRAINT statement_scope CHECK (
        octet_length(failure_prevented) <= 512 AND octet_length(owner_work) <= 512
        AND (NOT proposed OR (failure_prevented <> '' AND owner_work <> '' AND can_defer IS NOT NULL))
        AND (NOT pending OR (proposed AND NOT exclusion AND NOT removed))
        AND (NOT dropped_by_owner OR (exclusion AND NOT removed))
    );

-- Preserve exclusions the owner already made through a stuck review.
UPDATE end_result_statements AS e SET dropped_by_owner = true
WHERE e.exclusion AND NOT e.removed AND EXISTS (
    SELECT 1 FROM review_stuck k JOIN review_series s ON s.id = k.series_id
    WHERE s.project_id = e.project_id AND k.statement = 'E' || e.number AND k.decision = 3
);

-- Keep the exact proposal the owner saw, even after the draft is reopened.
CREATE TABLE proposal_decisions (
    project_id TEXT NOT NULL,
    number INT NOT NULL,
    revision INT NOT NULL,
    dropped INT NOT NULL CHECK (dropped IN (0, 1)),
    text TEXT NOT NULL,
    failure_prevented TEXT NOT NULL,
    owner_work TEXT NOT NULL,
    can_defer INT NOT NULL CHECK (can_defer IN (0, 1)),
    decided_at TEXT NOT NULL DEFAULT (lgtm_now()),
    PRIMARY KEY (project_id, number, revision),
    FOREIGN KEY (project_id, number) REFERENCES end_result_statements (project_id, number) ON DELETE CASCADE
) STRICT;
