-- Stage 1, part 3, sprint B: the end result of each project, with its numbered statements and the
-- earlier wordings of each statement, and the statements that a sprint delivers.

-- The end result's revision, next steps and the owner's agreement live beside the project's
-- phase. end_result_agreed of 0003 says whether the agreement holds; the owner's agreement sets
-- agreed_revision and agreed_at with it, and a reopen clears all three.
ALTER TABLE project_stages
    ADD COLUMN end_result_revision integer NOT NULL DEFAULT 0,
    ADD COLUMN next_steps text NOT NULL DEFAULT '',
    ADD COLUMN agreed_revision integer,
    ADD COLUMN agreed_at timestamptz,
    ADD CONSTRAINT project_stages_end_result CHECK (
        end_result_revision >= 0
        AND octet_length(next_steps) <= 4096
        AND (agreed_revision IS NULL) = (agreed_at IS NULL)
    );

-- A numbered statement of a project's end result. A number is never given twice in a project, and
-- a removed statement stays, marked removed.
CREATE TABLE end_result_statements (
    project_id text NOT NULL REFERENCES project_stages (project_id) ON DELETE CASCADE,
    number integer NOT NULL,
    text text NOT NULL,
    exclusion boolean NOT NULL,
    removed boolean NOT NULL DEFAULT false,
    -- The revision in which the statement got its current text.
    revision integer NOT NULL,
    PRIMARY KEY (project_id, number),
    CONSTRAINT end_result_statements_fields CHECK (
        number > 0 AND revision > 0 AND octet_length(text) BETWEEN 1 AND 2048
    )
);

-- An earlier text of a statement: the revision it belonged to, and the time until which it held.
-- The newest 16 of each statement are kept.
CREATE TABLE end_result_wordings (
    project_id text NOT NULL,
    number integer NOT NULL,
    revision integer NOT NULL,
    text text NOT NULL,
    until timestamptz NOT NULL DEFAULT transaction_timestamp(),
    PRIMARY KEY (project_id, number, revision),
    FOREIGN KEY (project_id, number) REFERENCES end_result_statements (project_id, number) ON DELETE CASCADE,
    CONSTRAINT end_result_wordings_fields CHECK (revision > 0 AND octet_length(text) BETWEEN 1 AND 2048)
);

-- The numbers of the end result's statements that a sprint delivers, in the lead's order.
ALTER TABLE sprints
    ADD COLUMN statements integer[] NOT NULL DEFAULT '{}',
    ADD CONSTRAINT sprints_statements CHECK (cardinality(statements) <= 128);
