-- A pause of a whole project, or of the team whose lead's identifier is team_id. The agents that it
-- stopped are those that are marked to resume while it lasts.
CREATE TABLE project_pauses (
    project_id text NOT NULL,
    team_id text NOT NULL DEFAULT '',
    paused_at timestamptz NOT NULL,
    by_agent_id text,
    PRIMARY KEY (project_id, team_id)
);

-- The one stall notice of a project. It exists while it lists at least one piece of work.
CREATE TABLE project_stalls (
    project_id text PRIMARY KEY,
    id text NOT NULL,
    announced_at timestamptz NOT NULL
);
CREATE TABLE stalled_work (
    project_id text NOT NULL,
    work_key text NOT NULL,
    kind integer NOT NULL,
    title text NOT NULL,
    body text NOT NULL,
    task_id text,
    sprint_id text,
    agent_id text,
    machine_id text,
    since timestamptz NOT NULL,
    cause integer NOT NULL DEFAULT 1,
    action integer NOT NULL DEFAULT 1,
    action_agent_id text,
    -- The assignment and the starts that the row shows. An action names it.
    revision text NOT NULL DEFAULT '',
    -- What brings the work back. It stands before the body when the cause is another one.
    way text NOT NULL DEFAULT '',
    PRIMARY KEY (project_id, work_key)
);
CREATE INDEX stalled_work_key ON stalled_work (work_key);

-- What a project waits for outside its own work, from the sweep that saw it first. A wait that a notice
-- announced stays without a time after its end, so that it is announced again only after progress.
CREATE TABLE project_long_waits (
    project_id text NOT NULL,
    wait_key text NOT NULL,
    since timestamptz,
    stall_id text NOT NULL DEFAULT '',
    progress text NOT NULL DEFAULT '',
    PRIMARY KEY (project_id, wait_key)
);

-- Work that waits on purpose. An empty task means the whole sprint.
CREATE TABLE work_waits (
    project_id text NOT NULL,
    sprint_id text NOT NULL,
    task_id text NOT NULL DEFAULT '',
    reason text NOT NULL,
    for_sprint_id text NOT NULL,
    for_task_id text NOT NULL DEFAULT '',
    by_agent_id text NOT NULL,
    since timestamptz NOT NULL,
    PRIMARY KEY (sprint_id, task_id)
);
CREATE INDEX work_waits_project ON work_waits (project_id);
