-- How far the dedicated agent got, a retry on a kept scan, and descriptions in bounded batches.
-- The owner's brief of 2026-12-18 asks that a failed agent never presents a folder map as a
-- complete analysis, that a retry reuses the valid scan, and that the descriptions of single files
-- and routes arrive in resumable batches that a refresh keeps. Each statement adds one column,
-- because the local SQLite store accepts one column for each statement.

-- True while the agent describes files and routes after the graph was saved. The stored stage
-- stays at building, because the local SQLite store cannot widen the stage's check.
ALTER TABLE architecture_jobs ADD COLUMN describing boolean NOT NULL DEFAULT false;
-- The number of the contract's ArchitectureAnalysis, and why the analysis is incomplete.
ALTER TABLE architecture_jobs ADD COLUMN analysis smallint NOT NULL DEFAULT 0;
ALTER TABLE architecture_jobs ADD COLUMN incomplete_sentence text NOT NULL DEFAULT '';
-- True when the job runs the agent again on what an earlier job kept.
ALTER TABLE architecture_jobs ADD COLUMN retry boolean NOT NULL DEFAULT false;
-- The plans that the server refused, and the first problems of the last one.
ALTER TABLE architecture_jobs ADD COLUMN plan_refusals bigint NOT NULL DEFAULT 0;
ALTER TABLE architecture_jobs ADD COLUMN last_refusal text NOT NULL DEFAULT '';
-- The progress of the descriptions, and the rounds of messages that asked for more.
ALTER TABLE architecture_jobs ADD COLUMN descriptions_done bigint NOT NULL DEFAULT 0;
ALTER TABLE architecture_jobs ADD COLUMN descriptions_required bigint NOT NULL DEFAULT 0;
ALTER TABLE architecture_jobs ADD COLUMN describe_rounds bigint NOT NULL DEFAULT 0;
ALTER TABLE architecture_jobs ADD COLUMN describe_stalls bigint NOT NULL DEFAULT 0;
ALTER TABLE architecture_jobs ADD COLUMN describe_done_at_round bigint NOT NULL DEFAULT 0;
ALTER TABLE architecture_jobs ADD COLUMN describing_started_at timestamptz;
-- How the agent's turns went: the outcome of the last turn that did not finish, the calls of tools
-- that the runner refused, and the last such call, so that the job says why the agent stopped.
ALTER TABLE architecture_jobs ADD COLUMN turn_outcome smallint NOT NULL DEFAULT 0;
ALTER TABLE architecture_jobs ADD COLUMN tools_refused bigint NOT NULL DEFAULT 0;
ALTER TABLE architecture_jobs ADD COLUMN refused_tool text NOT NULL DEFAULT '';
-- The graph that holds the scan which a retry of the job reuses, when the job's own copy was
-- dropped because that graph stores the same scan.
ALTER TABLE architecture_jobs ADD COLUMN scan_graph_id text NOT NULL DEFAULT '';

ALTER TABLE architecture_graphs ADD COLUMN analysis smallint NOT NULL DEFAULT 0;
ALTER TABLE architecture_graphs ADD COLUMN incomplete_sentence text NOT NULL DEFAULT '';
-- What stopped the analysis, such as a cancel or the end of the time. The counts of the sentence
-- come from the graph each time, by one rule, so they never go stale.
ALTER TABLE architecture_graphs ADD COLUMN incomplete_cause text NOT NULL DEFAULT '';

-- The accepted descriptions of single files and routes. One row per item and content of the item,
-- so a batch that arrives twice saves nothing twice, and an earlier graph keeps the description of
-- its own content after a later graph described the changed file. The fingerprint is the hash of
-- the file's content and the signature the hash of what the description depends on, so that a
-- refresh keeps the description of an unchanged file and asks for a new look at a changed
-- interface. The server keeps the newest few rows of each item; seq orders them.
CREATE TABLE architecture_descriptions (
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    item text NOT NULL,
    fingerprint text NOT NULL,
    signature text NOT NULL DEFAULT '',
    label text NOT NULL,
    summary text NOT NULL,
    job_id text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL,
    seq bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (repository_id, item, fingerprint)
);
