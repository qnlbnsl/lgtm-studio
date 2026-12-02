-- Stage 1, part 3, sprint C: review rounds. A sprint's plan review or product review is a series of
-- rounds. A round holds the findings of its review tasks and the points of each statement. A
-- statement that got stuck waits for the owner's decision. The Reviews part writes these tables,
-- and the Board reads them for the gate review_closed.

-- A review series: the plan review or the product review of one sprint.
CREATE TABLE review_series (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    sprint_id text NOT NULL REFERENCES sprints (id) ON DELETE CASCADE,
    -- 1 for a plan review, 2 for a product review.
    kind integer NOT NULL,
    -- The ReviewSeriesState of the contract: 1 open, 2 clean, 3 stuck, 4 waiting for approval,
    -- 5 accepted.
    state integer NOT NULL,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    CONSTRAINT review_series_once UNIQUE (sprint_id, kind),
    CONSTRAINT review_series_fields CHECK (kind BETWEEN 1 AND 2 AND state BETWEEN 1 AND 5)
);

CREATE INDEX review_series_project ON review_series (project_id, created_at);

-- A round of a series. A round is open until the lead closes it.
CREATE TABLE review_rounds (
    series_id text NOT NULL REFERENCES review_series (id) ON DELETE CASCADE,
    number integer NOT NULL,
    -- 1 for a full review, 2 for blockers and majors only.
    mode integer NOT NULL,
    approved_by_owner boolean NOT NULL DEFAULT false,
    scope_change text,
    opened_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    closed_at timestamptz,
    PRIMARY KEY (series_id, number),
    CONSTRAINT review_rounds_fields CHECK (
        number > 0 AND mode BETWEEN 1 AND 2
        AND (scope_change IS NULL OR octet_length(scope_change) BETWEEN 1 AND 1024)
    )
);

-- A finding of a review task of a round. The order within the round is the order of the finishes.
CREATE TABLE review_findings (
    id text PRIMARY KEY,
    series_id text NOT NULL,
    round integer NOT NULL,
    number integer NOT NULL,
    review_task_id text NOT NULL,
    -- Such as E3, P12 or O1. Empty for none.
    statement text NOT NULL,
    -- The severity as the reviewer wrote it, 0 when it gave a risk score.
    severity integer NOT NULL,
    risk_score integer,
    text text NOT NULL,
    -- The severity that counts: 1 minor, 2 major, 3 blocker.
    settled integer NOT NULL,
    repeats_finding_id text REFERENCES review_findings (id) ON DELETE SET NULL,
    FOREIGN KEY (series_id, round) REFERENCES review_rounds (series_id, number) ON DELETE CASCADE,
    CONSTRAINT review_findings_order UNIQUE (series_id, round, number),
    CONSTRAINT review_findings_fields CHECK (
        number > 0 AND octet_length(statement) <= 16
        AND severity BETWEEN 0 AND 3 AND settled BETWEEN 1 AND 3
        AND (risk_score IS NULL OR risk_score >= 0)
        AND octet_length(text) BETWEEN 1 AND 384
    )
);

-- The points of each statement in a closed round.
CREATE TABLE review_scores (
    series_id text NOT NULL,
    round integer NOT NULL,
    statement text NOT NULL,
    points integer NOT NULL,
    share_percent integer NOT NULL,
    stuck boolean NOT NULL,
    PRIMARY KEY (series_id, round, statement),
    FOREIGN KEY (series_id, round) REFERENCES review_rounds (series_id, number) ON DELETE CASCADE,
    CONSTRAINT review_scores_fields CHECK (points >= 0 AND share_percent BETWEEN 0 AND 100)
);

-- A statement that got stuck in a round, and the owner's decision about it.
CREATE TABLE review_stuck (
    series_id text NOT NULL,
    round integer NOT NULL,
    statement text NOT NULL,
    text text NOT NULL,
    reason text NOT NULL,
    -- The StatementDecision of the contract: 1 keep, 2 change, 3 drop. NULL while it waits.
    decision integer,
    new_text text,
    note text NOT NULL DEFAULT '',
    decided_at timestamptz,
    PRIMARY KEY (series_id, round, statement),
    FOREIGN KEY (series_id, round) REFERENCES review_rounds (series_id, number) ON DELETE CASCADE,
    CONSTRAINT review_stuck_fields CHECK (
        (decision IS NULL) = (decided_at IS NULL)
        AND (decision IS NULL OR decision BETWEEN 1 AND 3)
        AND (new_text IS NULL OR octet_length(new_text) BETWEEN 1 AND 2048)
        AND octet_length(note) <= 1024
    )
);

-- The owner's approvals of rounds. A round from the workflow's approval_from_round on opens only
-- after its approval.
CREATE TABLE review_approvals (
    series_id text NOT NULL REFERENCES review_series (id) ON DELETE CASCADE,
    round integer NOT NULL,
    note text NOT NULL,
    at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    PRIMARY KEY (series_id, round)
);

-- The owner's answers in a series, numbered from 1. A finding names the n-th as On.
CREATE TABLE review_answers (
    series_id text NOT NULL REFERENCES review_series (id) ON DELETE CASCADE,
    number integer NOT NULL,
    text text NOT NULL,
    at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    PRIMARY KEY (series_id, number),
    CONSTRAINT review_answers_fields CHECK (number > 0)
);

-- The round of a review task of a round.
ALTER TABLE tasks
    ADD COLUMN series_id text,
    ADD COLUMN round integer,
    ADD CONSTRAINT tasks_round CHECK ((series_id IS NULL) = (round IS NULL) AND (series_id IS NULL OR kind = 3));

CREATE INDEX tasks_round ON tasks (series_id, round) WHERE series_id IS NOT NULL;
