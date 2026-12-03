-- Stage 2, part 9, sprint I: the questions that an agent asks with the tool ask_owner, and what a
-- request carries beside its body. A question of the tool is not held by a runner: it has no
-- number of the runner, stays open past the agent's turn, and its answer reaches the agent as a
-- message of the server instead of the command AnswerRequest.
ALTER TABLE requests
    ADD COLUMN by_tool boolean NOT NULL DEFAULT false,
    ADD COLUMN recommendation text,
    ADD COLUMN rationale text,
    ADD COLUMN reference_links text[] NOT NULL DEFAULT '{}',
    ADD COLUMN task_id text,
    -- The sprint of the task when the question was asked.
    ADD COLUMN sprint_id text,
    -- The number of the end result's statement that the question is about.
    ADD COLUMN statement integer CHECK (statement > 0),
    -- The grant that a lead asks for, numbered as LeadGrantKind, or 0 for none.
    ADD COLUMN lead_grant smallint NOT NULL DEFAULT 0 CHECK (lead_grant BETWEEN 0 AND 2);

ALTER TABLE requests DROP CONSTRAINT requests_number_check;
ALTER TABLE requests ADD CONSTRAINT requests_number_check CHECK (number > 0 OR (by_tool AND number = 0));
