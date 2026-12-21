CREATE TABLE sprints (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    repository_id TEXT NOT NULL,
    number INT NOT NULL,
    name TEXT NOT NULL,
    goal TEXT NOT NULL,
    epic TEXT,
    priority INT NOT NULL,
    phase_id TEXT NOT NULL,
    lane INT NOT NULL,
    rank INT NOT NULL,
    depends_on TEXT NOT NULL CHECK (json_type(depends_on) = 'array'),
    plan TEXT NOT NULL,
    plan_path TEXT,
    workflow_sha256 BLOB NOT NULL,
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    phase_entered_at TEXT NOT NULL DEFAULT (lgtm_now()),
    last_task_number INT NOT NULL DEFAULT 0,
    fix INT NOT NULL DEFAULT false CHECK (fix IN (0, 1)),
    fix_reason TEXT,
    statements TEXT NOT NULL DEFAULT '[]' CHECK (json_type(statements) = 'array'),
    CONSTRAINT sprints_number UNIQUE (project_id, number),
    CONSTRAINT sprints_fields CHECK (
        number > 0 AND last_task_number >= 0
        AND octet_length(name) BETWEEN 1 AND 256
        AND octet_length(goal) BETWEEN 1 AND 4096
        AND (epic IS NULL OR octet_length(epic) <= 128)
        AND priority BETWEEN 1 AND 3
        AND lane BETWEEN 1 AND 4
        AND octet_length(phase_id) BETWEEN 1 AND 64
        AND json_array_length(depends_on) <= 32
        AND octet_length(plan) <= 32768
        AND (plan_path IS NULL OR octet_length(plan_path) BETWEEN 1 AND 1024)
        AND octet_length(workflow_sha256) = 32
    ),
    CONSTRAINT sprints_fix CHECK (
        fix = (fix_reason IS NOT NULL)
        AND (fix_reason IS NULL OR octet_length(fix_reason) BETWEEN 1 AND 1024)
    ),
    CONSTRAINT sprints_statements CHECK (json_array_length(statements) <= 128)
) STRICT;

CREATE TABLE sprint_outputs (
    sprint_id TEXT NOT NULL REFERENCES sprints (id) ON DELETE CASCADE,
    number INT NOT NULL,
    phase_id TEXT NOT NULL,
    text TEXT NOT NULL,
    url TEXT,
    at TEXT NOT NULL DEFAULT (lgtm_now()),
    by_owner INT NOT NULL CHECK (by_owner IN (0, 1)),
    gate_overridden INT NOT NULL DEFAULT false CHECK (gate_overridden IN (0, 1)),
    PRIMARY KEY (sprint_id, number),
    CONSTRAINT sprint_outputs_fields CHECK (
        number > 0 AND octet_length(text) <= CASE WHEN phase_id = 'inventory' THEN 8192 ELSE 4096 END
        AND (url IS NULL OR octet_length(url) BETWEEN 1 AND 2048)
    )
) STRICT;

CREATE TABLE tasks (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    sprint_id TEXT NOT NULL REFERENCES sprints (id) ON DELETE CASCADE,
    number INT NOT NULL,
    title TEXT NOT NULL,
    brief TEXT NOT NULL,
    kind INT NOT NULL,
    files TEXT NOT NULL CHECK (json_type(files) = 'array'),
    depends_on TEXT NOT NULL CHECK (json_type(depends_on) = 'array'),
    done_when TEXT NOT NULL,
    complexity INT NOT NULL,
    plan_section TEXT,
    state TEXT NOT NULL,
    holder_agent_id TEXT,
    outcome INT,
    summary TEXT NOT NULL DEFAULT '',
    "commit" TEXT,
    files_changed TEXT NOT NULL DEFAULT '[]' CHECK (json_type(files_changed) = 'array'),
    handoff_note TEXT NOT NULL DEFAULT '',
    added_by_owner INT NOT NULL CHECK (added_by_owner IN (0, 1)),
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    last_event_number INT NOT NULL DEFAULT 0,
    tests_task_id TEXT,
    subject_task_id TEXT,
    verdict INT,
    grade INT,
    flags TEXT NOT NULL DEFAULT '[]' CHECK (json_type(flags) = 'array'),
    same_vendor INT NOT NULL DEFAULT false CHECK (same_vendor IN (0, 1)),
    completed_by_agent_id TEXT,
    series_id TEXT,
    round INT,
    work_area INT NOT NULL DEFAULT 0,
    complexity_reason TEXT NOT NULL DEFAULT '',
    required_capabilities TEXT NOT NULL DEFAULT '[]' CHECK (json_type(required_capabilities) = 'array'),
    read_only_boundary INT NOT NULL DEFAULT false CHECK (read_only_boundary IN (0, 1)),
    classification_revision INT NOT NULL DEFAULT 1,
    paired_build_task_id TEXT,
    whole_flow_review INT NOT NULL DEFAULT false CHECK (whole_flow_review IN (0, 1)),
    CONSTRAINT tasks_number UNIQUE (sprint_id, number),
    CONSTRAINT tasks_state CHECK (state IN ('queued', 'claimed', 'review', 'blocked', 'done', 'dropped')),
    CONSTRAINT tasks_review_fields CHECK (
        (verdict IS NULL OR verdict BETWEEN 1 AND 2)
        AND (grade IS NULL OR grade BETWEEN 0 AND 10)
        AND json_array_length(flags) <= 5
        AND (subject_task_id IS NULL OR kind = 3)
        AND (tests_task_id IS NULL OR kind = 1)
    ),
    CONSTRAINT tasks_round CHECK ((series_id IS NULL) = (round IS NULL) AND (series_id IS NULL OR kind = 3)),
    CONSTRAINT tasks_fields CHECK (
        number > 0 AND last_event_number >= 0
        AND octet_length(title) BETWEEN 1 AND 256
        AND octet_length(brief) BETWEEN 1 AND 16384
        AND kind BETWEEN 1 AND 4
        AND json_array_length(files) <= 64
        AND json_array_length(depends_on) <= 32
        AND octet_length(done_when) <= 4096
        AND complexity BETWEEN 1 AND 3
        AND (plan_section IS NULL OR octet_length(plan_section) <= 256)
        AND (outcome IS NULL OR outcome BETWEEN 1 AND 3)
        AND octet_length(summary) <= 20480
        AND ("commit" IS NULL OR "commit" REGEXP '^([0-9a-f]{40}|[0-9a-f]{64})$')
        AND json_array_length(files_changed) <= 256
        AND octet_length(handoff_note) <= 4096
    ),
    CONSTRAINT tasks_holder CHECK (
     (state IN ('claimed','review') AND holder_agent_id IS NOT NULL)
     OR state='blocked'
     OR (state IN ('queued','done','dropped') AND holder_agent_id IS NULL)
    )
) STRICT;

CREATE TABLE task_events (
    task_id TEXT NOT NULL REFERENCES tasks (id) ON DELETE CASCADE,
    number INT NOT NULL,
    at TEXT NOT NULL DEFAULT (lgtm_now()),
    kind INT NOT NULL,
    agent_id TEXT,
    by_owner INT NOT NULL CHECK (by_owner IN (0, 1)),
    harness TEXT NOT NULL DEFAULT '',
    model_id TEXT NOT NULL DEFAULT '',
    effort_id TEXT NOT NULL DEFAULT '',
    outcome INT,
    "commit" TEXT,
    note TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (task_id, number),
    CONSTRAINT task_events_fields CHECK (
        number > 0 AND kind BETWEEN 1 AND 8
        AND (outcome IS NULL OR outcome BETWEEN 1 AND 3)
        AND octet_length(note) <= 1024
    )
) STRICT;

CREATE TABLE channels (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    kind INT NOT NULL,
    name TEXT NOT NULL,
    lead_agent_id TEXT,
    member_a TEXT,
    member_b TEXT,
    last_sequence INT NOT NULL DEFAULT 0,
    last_post_at TEXT,
    archived INT NOT NULL DEFAULT false CHECK (archived IN (0, 1)),
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    CONSTRAINT channels_fields CHECK (
        kind BETWEEN 1 AND 3 AND last_sequence >= 0
        AND octet_length(name) BETWEEN 1 AND 512
        AND ((kind = 1) = (lead_agent_id IS NOT NULL))
        AND ((kind = 2) = (member_a IS NOT NULL AND member_b IS NOT NULL))
    )
) STRICT;

CREATE TABLE posts (
    id TEXT NOT NULL UNIQUE,
    ord INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id TEXT NOT NULL,
    channel_id TEXT NOT NULL REFERENCES channels (id) ON DELETE CASCADE,
    sequence INT NOT NULL,
    author_agent_id TEXT,
    kind INT NOT NULL,
    text TEXT NOT NULL,
    to_agent_ids TEXT NOT NULL CHECK (json_type(to_agent_ids) = 'array'),
    to_owner INT NOT NULL CHECK (to_owner IN (0, 1)),
    needs_reply INT NOT NULL CHECK (needs_reply IN (0, 1)),
    status INT NOT NULL,
    reply_to_post_id TEXT REFERENCES posts (id),
    task_id TEXT,
    sent_at TEXT NOT NULL DEFAULT (lgtm_now()),
    answered_at TEXT,
    purged INT NOT NULL DEFAULT false CHECK (purged IN (0, 1)),
    CONSTRAINT posts_sequence UNIQUE (channel_id, sequence),
    CONSTRAINT posts_fields CHECK (
        sequence > 0 AND kind BETWEEN 1 AND 8
        AND octet_length(text) BETWEEN 1 AND 8192
        AND json_array_length(to_agent_ids) <= 256
        AND status BETWEEN 1 AND 4
        AND (status = 1) = (NOT needs_reply)
        AND (status IN (3, 4)) = (answered_at IS NOT NULL)
    )
) STRICT;

CREATE TABLE channel_reads (
    channel_id TEXT NOT NULL REFERENCES channels (id) ON DELETE CASCADE,
    reader TEXT NOT NULL,
    sequence INT NOT NULL,
    PRIMARY KEY (channel_id, reader),
    CONSTRAINT channel_reads_fields CHECK (sequence >= 0)
) STRICT;

CREATE TABLE project_stages (
    project_id TEXT PRIMARY KEY,
    repository_id TEXT NOT NULL,
    phase_id TEXT NOT NULL,
    phase_entered_at TEXT NOT NULL DEFAULT (lgtm_now()),
    workflow_sha256 BLOB NOT NULL,
    end_result_agreed INT NOT NULL DEFAULT false CHECK (end_result_agreed IN (0, 1)),
    end_result_revision INT NOT NULL DEFAULT 0,
    next_steps TEXT NOT NULL DEFAULT '',
    agreed_revision INT,
    agreed_at TEXT,
    screens_change INT CHECK (screens_change IN (0, 1)),
    screen_change_after_mockup_revision INT,
    CONSTRAINT project_stages_fields CHECK (
        octet_length(phase_id) BETWEEN 1 AND 64
        AND octet_length(workflow_sha256) = 32
    ),
    CONSTRAINT project_stages_end_result CHECK (
        end_result_revision >= 0
        AND octet_length(next_steps) <= 4096
        AND (agreed_revision IS NULL) = (agreed_at IS NULL)
    ),
    CONSTRAINT project_stages_screen_decision CHECK (
        (screen_change_after_mockup_revision IS NOT NULL) = (screens_change IS TRUE)
        AND screen_change_after_mockup_revision >= 0
        AND (screens_change IS NULL OR end_result_agreed)
    )
) STRICT;

CREATE TABLE project_outputs (
    project_id TEXT NOT NULL REFERENCES project_stages (project_id) ON DELETE CASCADE,
    number INT NOT NULL,
    phase_id TEXT NOT NULL,
    text TEXT NOT NULL,
    url TEXT,
    at TEXT NOT NULL DEFAULT (lgtm_now()),
    by_owner INT NOT NULL CHECK (by_owner IN (0, 1)),
    gate_overridden INT NOT NULL DEFAULT false CHECK (gate_overridden IN (0, 1)),
    PRIMARY KEY (project_id, number),
    CONSTRAINT project_outputs_fields CHECK (
        number > 0 AND octet_length(text) <= 4096
        AND (url IS NULL OR octet_length(url) BETWEEN 1 AND 2048)
    )
) STRICT;

CREATE TABLE end_result_statements (
    project_id TEXT NOT NULL REFERENCES project_stages (project_id) ON DELETE CASCADE,
    number INT NOT NULL,
    text TEXT NOT NULL,
    exclusion INT NOT NULL CHECK (exclusion IN (0, 1)),
    removed INT NOT NULL DEFAULT false CHECK (removed IN (0, 1)),
    revision INT NOT NULL,
    PRIMARY KEY (project_id, number),
    CONSTRAINT end_result_statements_fields CHECK (
        number > 0 AND revision > 0 AND octet_length(text) BETWEEN 1 AND 2048
    )
) STRICT;

CREATE TABLE end_result_wordings (
    project_id TEXT NOT NULL,
    number INT NOT NULL,
    revision INT NOT NULL,
    text TEXT NOT NULL,
    until TEXT NOT NULL DEFAULT (lgtm_now()),
    PRIMARY KEY (project_id, number, revision),
    FOREIGN KEY (project_id, number) REFERENCES end_result_statements (project_id, number) ON DELETE CASCADE,
    CONSTRAINT end_result_wordings_fields CHECK (revision > 0 AND octet_length(text) BETWEEN 1 AND 2048)
) STRICT;

CREATE TABLE teams (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    number INT NOT NULL,
    name TEXT NOT NULL,
    sprint_ids TEXT NOT NULL CHECK (json_type(sprint_ids) = 'array'),
    deleted INT NOT NULL DEFAULT false CHECK (deleted IN (0, 1)),
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    CONSTRAINT teams_number UNIQUE (project_id, number),
    CONSTRAINT teams_fields CHECK (
        number > 0 AND octet_length(name) BETWEEN 1 AND 128 AND json_array_length(sprint_ids) <= 128
    )
) STRICT;

CREATE TABLE review_series (
    id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    sprint_id TEXT NOT NULL REFERENCES sprints (id) ON DELETE CASCADE,
    kind INT NOT NULL,
    state INT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (lgtm_now()),
    CONSTRAINT review_series_once UNIQUE (sprint_id, kind),
    CONSTRAINT review_series_fields CHECK (kind BETWEEN 1 AND 2 AND state BETWEEN 1 AND 5)
) STRICT;

CREATE TABLE review_modes (
    id INT PRIMARY KEY
) STRICT;

INSERT INTO review_modes VALUES (1), (2);

CREATE TABLE review_rounds (
    series_id TEXT NOT NULL REFERENCES review_series (id) ON DELETE CASCADE,
    number INT NOT NULL,
    mode INT NOT NULL REFERENCES review_modes (id),
    approved_by_owner INT NOT NULL DEFAULT false CHECK (approved_by_owner IN (0, 1)),
    scope_change TEXT,
    opened_at TEXT NOT NULL DEFAULT (lgtm_now()),
    closed_at TEXT,
    PRIMARY KEY (series_id, number),
    CONSTRAINT review_rounds_fields CHECK (
        number > 0
        AND (scope_change IS NULL OR octet_length(scope_change) BETWEEN 1 AND 1024)
    )
) STRICT;

CREATE TABLE review_findings (
    id TEXT PRIMARY KEY,
    series_id TEXT NOT NULL,
    round INT NOT NULL,
    number INT NOT NULL,
    review_task_id TEXT NOT NULL,
    statement TEXT NOT NULL,
    severity INT NOT NULL,
    risk_score INT,
    text TEXT NOT NULL,
    settled INT NOT NULL,
    repeats_finding_id TEXT REFERENCES review_findings (id) ON DELETE SET NULL,
    FOREIGN KEY (series_id, round) REFERENCES review_rounds (series_id, number) ON DELETE CASCADE,
    CONSTRAINT review_findings_order UNIQUE (series_id, round, number),
    CONSTRAINT review_findings_fields CHECK (
        number > 0 AND octet_length(statement) <= 16
        AND severity BETWEEN 0 AND 3 AND settled BETWEEN 1 AND 3
        AND (risk_score IS NULL OR risk_score >= 0)
        AND octet_length(text) BETWEEN 1 AND 384
    )
) STRICT;

CREATE TABLE review_scores (
    series_id TEXT NOT NULL,
    round INT NOT NULL,
    statement TEXT NOT NULL,
    points INT NOT NULL,
    share_percent INT NOT NULL,
    stuck INT NOT NULL CHECK (stuck IN (0, 1)),
    PRIMARY KEY (series_id, round, statement),
    FOREIGN KEY (series_id, round) REFERENCES review_rounds (series_id, number) ON DELETE CASCADE,
    CONSTRAINT review_scores_fields CHECK (points >= 0 AND share_percent BETWEEN 0 AND 100)
) STRICT;

CREATE TABLE review_stuck (
    series_id TEXT NOT NULL,
    round INT NOT NULL,
    statement TEXT NOT NULL,
    text TEXT NOT NULL,
    reason TEXT NOT NULL,
    decision INT,
    new_text TEXT,
    note TEXT NOT NULL DEFAULT '',
    decided_at TEXT,
    PRIMARY KEY (series_id, round, statement),
    FOREIGN KEY (series_id, round) REFERENCES review_rounds (series_id, number) ON DELETE CASCADE,
    CONSTRAINT review_stuck_fields CHECK (
        (decision IS NULL) = (decided_at IS NULL)
        AND (decision IS NULL OR decision BETWEEN 1 AND 3)
        AND (new_text IS NULL OR octet_length(new_text) BETWEEN 1 AND 2048)
        AND octet_length(note) <= 1024
    )
) STRICT;

CREATE TABLE review_approvals (
    series_id TEXT NOT NULL REFERENCES review_series (id) ON DELETE CASCADE,
    round INT NOT NULL,
    note TEXT NOT NULL,
    at TEXT NOT NULL DEFAULT (lgtm_now()),
    PRIMARY KEY (series_id, round)
) STRICT;

CREATE TABLE review_answers (
    series_id TEXT NOT NULL REFERENCES review_series (id) ON DELETE CASCADE,
    number INT NOT NULL,
    text TEXT NOT NULL,
    at TEXT NOT NULL DEFAULT (lgtm_now()),
    PRIMARY KEY (series_id, number),
    CONSTRAINT review_answers_fields CHECK (number > 0)
) STRICT;

CREATE TABLE team_need_to_know (
    team_id TEXT PRIMARY KEY,
    project_id TEXT NOT NULL,
    need_to_know INT NOT NULL CHECK (need_to_know IN (0, 1))
) STRICT;

CREATE TABLE opening_stages (
    start_id TEXT PRIMARY KEY,
    agent_id TEXT NOT NULL,
    turn INT NOT NULL,
    phase_id TEXT NOT NULL,
    CONSTRAINT opening_stages_fields CHECK (octet_length(phase_id) BETWEEN 1 AND 64 AND turn > 0)
) STRICT;

CREATE INDEX sprints_repository ON sprints (repository_id, id);

CREATE INDEX tasks_project ON tasks (project_id, created_at, id);

CREATE INDEX tasks_holder ON tasks (holder_agent_id) WHERE holder_agent_id IS NOT NULL;

CREATE UNIQUE INDEX tasks_one_claim ON tasks (holder_agent_id) WHERE state = 'claimed';

CREATE INDEX channels_project ON channels (project_id, created_at, id);

CREATE UNIQUE INDEX channels_team ON channels (lead_agent_id) WHERE kind = 1;

CREATE UNIQUE INDEX channels_direct ON channels (project_id, member_a, member_b) WHERE kind = 2;

CREATE INDEX posts_project ON posts (project_id, ord);

CREATE INDEX posts_channel ON posts (channel_id, sequence);

CREATE INDEX posts_open ON posts (project_id, ord) WHERE status = 2;

CREATE INDEX posts_open_author ON posts (author_agent_id) WHERE status = 2;

CREATE INDEX teams_project ON teams (project_id, created_at, id);

CREATE UNIQUE INDEX channels_leads ON channels (project_id) WHERE kind = 3;

CREATE INDEX tasks_subject ON tasks (subject_task_id) WHERE subject_task_id IS NOT NULL;

CREATE INDEX review_series_project ON review_series (project_id, created_at);

CREATE INDEX tasks_round ON tasks (series_id, round) WHERE series_id IS NOT NULL;
