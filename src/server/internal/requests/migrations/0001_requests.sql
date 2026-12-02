-- Stage 1, part 2: the requests that agents wait on, the standing rules of each project, and the
-- owner's permission settings.

-- One request that an agent waited or waits on. The body is the link's PermissionAsked or
-- QuestionAsked, encoded, which has the wire form of the public message of the same name. A
-- request is open until it is answered or closes for another reason.
CREATE TABLE requests (
    id text PRIMARY KEY,
    agent_id text NOT NULL,
    project_id text NOT NULL,
    machine_id text NOT NULL,
    start_id text NOT NULL,
    run_id text NOT NULL,
    turn bigint NOT NULL CHECK (turn > 0),
    -- The runner's number of the request within its session.
    number bigint NOT NULL CHECK (number > 0),
    -- The thread item that shows the card.
    thread_item bigint NOT NULL,
    asked_at timestamptz NOT NULL,
    kind text NOT NULL CHECK (kind IN ('permission', 'question')),
    body bytea NOT NULL,
    -- The action of a permission request, numbered as RequestAction, or 0 for a question.
    action smallint NOT NULL CHECK (action BETWEEN 0 AND 7),
    -- The agent's folder when it asked. A folder rule is relative to it. Empty when unknown.
    agent_folder text NOT NULL DEFAULT '',
    open boolean NOT NULL DEFAULT true,
    -- How the request closed, numbered as RequestOutcome, or 0 while it is open.
    outcome smallint NOT NULL DEFAULT 0 CHECK (outcome BETWEEN 0 AND 13),
    closed_at timestamptz,
    -- The public RequestAnswer, encoded, of a request that the owner, a rule or the level answered.
    answer bytea,
    -- The rule that answered the request, or that its answer made.
    rule_id text,
    -- The command AnswerRequest that carries the answer to the machine.
    command_id text,
    CHECK (open = (outcome = 0) AND open = (closed_at IS NULL))
);
CREATE INDEX requests_open_start ON requests (start_id, number) WHERE open;
CREATE INDEX requests_open_agent ON requests (agent_id) WHERE open;
CREATE INDEX requests_open_project ON requests (project_id) WHERE open;
CREATE INDEX requests_open_machine ON requests (machine_id) WHERE open;
CREATE INDEX requests_closed ON requests (closed_at DESC, id DESC) WHERE NOT open;
CREATE INDEX requests_command ON requests (command_id) WHERE command_id IS NOT NULL;

-- A standing rule of one project. It allows or denies the requests of its action whose subject it
-- matches. The text is the command, the first two words, the folder relative to the agent's
-- folder, the host, or the tool's name.
CREATE TABLE permission_rules (
    id text PRIMARY KEY,
    project_id text NOT NULL,
    allow boolean NOT NULL,
    action smallint NOT NULL CHECK (action BETWEEN 1 AND 5),
    match_kind text NOT NULL CHECK (match_kind IN ('command', 'command_prefix', 'folder', 'host', 'tool')),
    match_text text NOT NULL,
    tool_server text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    from_request_id text NOT NULL
);
CREATE UNIQUE INDEX permission_rules_match ON permission_rules (project_id, allow, action, match_kind, match_text, tool_server);

-- The one record of the owner's permission settings. Without a row the defaults apply: automatic
-- review for a lead and for a worker, and standing rules on.
CREATE TABLE permission_settings (
    id smallint PRIMARY KEY CHECK (id = 1),
    lead_level integer NOT NULL CHECK (lead_level BETWEEN 1 AND 5),
    worker_level integer NOT NULL CHECK (worker_level BETWEEN 1 AND 5),
    rules_answer boolean NOT NULL
);
