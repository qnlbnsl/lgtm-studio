-- The Architecture of repositories. The owner decided on 2026-12-15 that the server owns the jobs,
-- the graphs and their history, and that nothing analyses a repository until a person asks for it.
-- Every row belongs to one repository and goes with it. The tables hold what a client's scan
-- sent, which is paths, names, lines and sentences of documentation, and no file content.

-- What a repository's Architecture keeps beside its graphs: the dedicated conversation, the
-- account that the person chose for it, the version of the corrections, and the last comparison
-- of the newest graph with its checkout.
CREATE TABLE architecture_repositories (
    repository_id text PRIMARY KEY REFERENCES repositories (id) ON DELETE CASCADE,
    chat_id text NOT NULL DEFAULT '',
    agent_id text NOT NULL DEFAULT '',
    -- The client that runs the dedicated agent.
    client_id text NOT NULL DEFAULT '',
    harness text NOT NULL DEFAULT '',
    sign_in_id text NOT NULL DEFAULT '',
    model_id text NOT NULL DEFAULT '',
    effort_id text NOT NULL DEFAULT '',
    -- Every saved or removed correction adds one, so that a built graph knows when it is old.
    corrections_version bigint NOT NULL DEFAULT 0,
    -- The encoded ArchitectureFreshness of the graph named beside it.
    freshness bytea,
    freshness_graph_id text NOT NULL DEFAULT '',
    -- True after the person cancelled a job while the agent planned. The agent's next plan is then
    -- refused, until its turn ends or it receives another message.
    discard_plans boolean NOT NULL DEFAULT false
);
CREATE INDEX architecture_repositories_agent ON architecture_repositories (agent_id);

-- One analysis of one repository. State and stage hold the numbers of the contract's enums.
CREATE TABLE architecture_jobs (
    id text PRIMARY KEY,
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    state smallint NOT NULL CHECK (state BETWEEN 1 AND 4),
    stage smallint NOT NULL CHECK (stage BETWEEN 1 AND 4),
    folder_id text NOT NULL,
    machine_id text NOT NULL,
    machine_name text NOT NULL DEFAULT '',
    checkout_path text NOT NULL,
    use_agent boolean NOT NULL,
    refresh boolean NOT NULL,
    harness text NOT NULL DEFAULT '',
    sign_in_id text NOT NULL DEFAULT '',
    model_id text NOT NULL DEFAULT '',
    effort_id text NOT NULL DEFAULT '',
    files_done bigint NOT NULL DEFAULT 0,
    files_total bigint NOT NULL DEFAULT 0,
    files_reused bigint NOT NULL DEFAULT 0,
    activity text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    finished_at timestamptz,
    tokens bigint NOT NULL DEFAULT 0,
    cost_micros bigint NOT NULL DEFAULT 0,
    priced boolean NOT NULL DEFAULT false,
    -- True while a later end of a turn of the agent may still add to the job's cost.
    cost_open boolean NOT NULL DEFAULT false,
    failure smallint NOT NULL DEFAULT 0,
    failure_sentence text NOT NULL DEFAULT '',
    graph_id text NOT NULL DEFAULT '',
    -- The warnings, one on each line.
    warnings text NOT NULL DEFAULT '',
    revision text NOT NULL DEFAULT '',
    -- The server process that drives the job, and until when its claim holds without renewal.
    owner text NOT NULL DEFAULT '',
    lease_until timestamptz,
    -- The server process that asked the client to scan. Another process that later finds the scan
    -- gone knows that a restart of the server came between.
    scan_owner text NOT NULL DEFAULT '',
    scan_started boolean NOT NULL DEFAULT false,
    result_bytes bigint NOT NULL DEFAULT 0,
    result_sha256 bytea,
    -- The compressed scan between its transfer and the saved graph.
    scan bytea,
    -- The encoded plan that the agent submitted and the server accepted.
    plan bytea,
    plan_accepted boolean NOT NULL DEFAULT false,
    planning_started_at timestamptz,
    -- The turns of the agent that ended without an accepted plan since the last message to it.
    turns_ended bigint NOT NULL DEFAULT 0,
    nudged boolean NOT NULL DEFAULT false,
    -- The graph whose boundaries a refresh keeps.
    base_graph_id text NOT NULL DEFAULT ''
);
-- A repository has at most one running job.
CREATE UNIQUE INDEX architecture_jobs_running ON architecture_jobs (repository_id) WHERE state = 1;
CREATE INDEX architecture_jobs_repository ON architecture_jobs (repository_id, started_at);

-- One saved graph. The server builds what the page reads from the scan, the plan and the
-- corrections, so it stores those and not the built graph. Only the newest two graphs keep their
-- scan. An older graph stays in the history as its description.
CREATE TABLE architecture_graphs (
    id text PRIMARY KEY,
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    -- The place of the graph among the graphs of its repository, from 1.
    seq bigint NOT NULL,
    job_id text NOT NULL DEFAULT '',
    revision text NOT NULL DEFAULT '',
    fingerprint text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    agent_reviewed boolean NOT NULL,
    folder_id text NOT NULL,
    machine_id text NOT NULL,
    machine_name text NOT NULL DEFAULT '',
    checkout_path text NOT NULL,
    -- The encoded ArchitectureGraphInfo.
    info bytea NOT NULL,
    -- The encoded ArchitecturePlan. NULL when the boundaries follow the folders.
    plan bytea,
    scan bytea
);
CREATE UNIQUE INDEX architecture_graphs_repository ON architecture_graphs (repository_id, seq);

-- The corrections of the person. They outlive every refresh.
CREATE TABLE architecture_corrections (
    id text PRIMARY KEY,
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    -- The encoded ArchitectureCorrection.
    body bytea NOT NULL
);
CREATE INDEX architecture_corrections_repository ON architecture_corrections (repository_id, created_at);

-- The newest answers of the dedicated agent. The server keeps eight for each repository.
CREATE TABLE architecture_answers (
    id text PRIMARY KEY,
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    -- The place of the answer among the answers of its repository, from 1.
    seq bigint NOT NULL,
    created_at timestamptz NOT NULL,
    -- The encoded ArchitectureAnswer.
    body bytea NOT NULL
);
CREATE UNIQUE INDEX architecture_answers_repository ON architecture_answers (repository_id, seq);
