-- Stage 2, part 9, sprint D: the stall watch. The design numbered this file 0015, which was taken.
--
-- The tables of tasks and teams belong to the Board part, which migrates after this part, so these
-- tables name a task or a team by identifier only, without a foreign key.

-- One stall of an agent: the turn in which it stayed silent for its time. An agent stalls at most
-- once in a turn. The task is the task that a worker held then, which decides whether stalls are on
-- the same work. A wake, a notice to the lead or to the owner, and a replacement are each recorded
-- when they happen.
CREATE TABLE agent_stalls (
    agent_id text NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    turn bigint NOT NULL,
    task_id text,
    noticed_at timestamptz NOT NULL,
    woken_at timestamptz,
    told_at timestamptz,
    told_owner boolean NOT NULL DEFAULT false,
    replaced boolean NOT NULL DEFAULT false,
    PRIMARY KEY (agent_id, turn),
    CONSTRAINT agent_stalls_fields CHECK (turn > 0 AND (NOT told_owner OR told_at IS NOT NULL))
);

-- The assignments and claims of tasks whose holder had not started when the assigned time passed.
-- The lead hears of each one once.
CREATE TABLE task_assignment_stalls (
    task_id text NOT NULL,
    event_number integer NOT NULL,
    told_at timestamptz NOT NULL,
    PRIMARY KEY (task_id, event_number)
);

-- The tries of an agent that a usage limit stopped. turn is the usage-limited turn that the watch
-- last acted on, tries counts the tries since the agent's last turn that no usage limit ended, and
-- given_up says that the watch stopped the agent after its last try.
CREATE TABLE agent_usage_waits (
    agent_id text PRIMARY KEY REFERENCES agents (id) ON DELETE CASCADE,
    turn bigint NOT NULL,
    tries integer NOT NULL,
    given_up boolean NOT NULL DEFAULT false,
    at timestamptz NOT NULL,
    CONSTRAINT agent_usage_waits_fields CHECK (turn > 0 AND tries >= 0)
);

-- Each failed start of an agent whose harness process died, as the watch decided it: the start
-- that resumed it, or none when the restarts of the hour were used up or the resume was refused.
CREATE TABLE agent_crash_restarts (
    agent_id text NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    failed_start_id text NOT NULL,
    at timestamptz NOT NULL,
    resumed_start_id text,
    PRIMARY KEY (agent_id, failed_start_id)
);

CREATE INDEX agent_crash_restarts_resumed ON agent_crash_restarts (agent_id, at) WHERE resumed_start_id IS NOT NULL;

-- The idle teams that the watch closed, by the start of the team lead that it stopped.
CREATE TABLE team_idle_closes (
    team_lead_id text NOT NULL REFERENCES agents (id) ON DELETE CASCADE,
    start_id text NOT NULL,
    closed_at timestamptz NOT NULL,
    PRIMARY KEY (team_lead_id, start_id)
);
