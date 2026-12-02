-- Stage 1, part 3, sprint B: reviews of the other vendor, tests written first, and the result of a
-- review task.

ALTER TABLE tasks
    -- The tests task of a build task. The build task depends on it.
    ADD COLUMN tests_task_id text,
    -- The task that a review task that the server added reviews.
    ADD COLUMN subject_task_id text,
    -- The verdict of a finished review task: 1 for pass, 2 for changes.
    ADD COLUMN verdict integer,
    -- The grade of a finished review task, from 0 to 10.
    ADD COLUMN grade integer,
    -- The flags of the model ledger that a review task raised.
    ADD COLUMN flags integer[] NOT NULL DEFAULT '{}',
    -- True when a review task's holder runs on the vendor of its subject's holder.
    ADD COLUMN same_vendor boolean NOT NULL DEFAULT false,
    -- The agent that last finished the task as complete: the author of a tests task.
    ADD COLUMN completed_by_agent_id text,
    ADD CONSTRAINT tasks_review_fields CHECK (
        (verdict IS NULL OR verdict BETWEEN 1 AND 2)
        AND (grade IS NULL OR grade BETWEEN 0 AND 10)
        AND cardinality(flags) <= 5
        AND (subject_task_id IS NULL OR kind = 3)
        AND (tests_task_id IS NULL OR kind = 1)
    );

CREATE INDEX tasks_subject ON tasks (subject_task_id) WHERE subject_task_id IS NOT NULL;
