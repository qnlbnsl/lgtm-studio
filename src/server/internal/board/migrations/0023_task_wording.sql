-- The wording that a worker was given with its task: the statements of its sprint and the
-- exclusions of the project, each in the revision that held when the task was handed out. A result
-- answers this wording, however late it arrives.
CREATE TABLE task_wordings (
    task_id text NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    number integer NOT NULL,
    revision integer NOT NULL,
    exclusion boolean NOT NULL,
    PRIMARY KEY (task_id, number)
);

-- The statements that the lead says a task delivers. Empty when the lead named none.
CREATE TABLE task_statements (
    task_id text NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    number integer NOT NULL,
    PRIMARY KEY (task_id, number)
);
