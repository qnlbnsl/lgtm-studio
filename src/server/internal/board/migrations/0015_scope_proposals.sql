-- Existing statements keep their original agreement. An additional proposal
-- never derives approval from an earlier agreement of the project.
ALTER TABLE end_result_statements
    ADD COLUMN proposed boolean NOT NULL DEFAULT false,
    ADD COLUMN failure_prevented text NOT NULL DEFAULT '',
    ADD COLUMN owner_work text NOT NULL DEFAULT '',
    ADD COLUMN can_defer boolean,
    ADD COLUMN pending boolean NOT NULL DEFAULT false,
    ADD COLUMN dropped_by_owner boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT statement_scope CHECK (
        octet_length(failure_prevented) <= 512 AND octet_length(owner_work) <= 512
        AND (NOT proposed OR (failure_prevented <> '' AND owner_work <> '' AND can_defer IS NOT NULL))
        AND (NOT pending OR (proposed AND NOT exclusion AND NOT removed))
        AND (NOT dropped_by_owner OR (exclusion AND NOT removed))
    );

-- Preserve exclusions the owner already made through a stuck review.
UPDATE end_result_statements e SET dropped_by_owner = true
WHERE e.exclusion AND NOT e.removed AND EXISTS (
    SELECT 1 FROM review_stuck k JOIN review_series s ON s.id = k.series_id
    WHERE s.project_id = e.project_id AND k.statement = 'E' || e.number AND k.decision = 3
);

-- Keep the exact proposal the owner saw, even after the draft is reopened.
CREATE TABLE proposal_decisions (
    project_id text NOT NULL,
    number integer NOT NULL,
    revision integer NOT NULL,
    dropped boolean NOT NULL,
    text text NOT NULL,
    failure_prevented text NOT NULL,
    owner_work text NOT NULL,
    can_defer boolean NOT NULL,
    decided_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    PRIMARY KEY (project_id, number, revision),
    FOREIGN KEY (project_id, number) REFERENCES end_result_statements (project_id, number) ON DELETE CASCADE
);
