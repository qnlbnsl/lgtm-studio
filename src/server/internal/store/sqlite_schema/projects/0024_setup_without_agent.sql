CREATE TABLE repositories (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL CHECK (name <> ''),
    main_branch TEXT NOT NULL,
    remote TEXT CHECK (remote <> ''),
    first_commit TEXT CHECK (first_commit <> ''),
    remote_omitted INT NOT NULL CHECK (remote_omitted IN (0, 1)),
    tracked INT NOT NULL DEFAULT false CHECK (tracked IN (0, 1)),
    clone_link TEXT CHECK (octet_length(clone_link) BETWEEN 1 AND 2048),
    removed INT NOT NULL DEFAULT false CHECK (removed IN (0, 1)),
    letters TEXT NOT NULL DEFAULT '' UNIQUE REFERENCES repository_identifiers (letters),
    root_commits TEXT NOT NULL DEFAULT '[]'
        CHECK (json_array_length(root_commits) <= 32 AND instr(root_commits, 'null') = 0) CHECK (json_type(root_commits) = 'array'),
    CONSTRAINT repositories_remote_omitted CHECK (NOT remote_omitted OR remote IS NULL),
    CONSTRAINT repositories_main_branch_check CHECK (main_branch <> '' OR tracked),
    CONSTRAINT repositories_tracked_link CHECK (NOT tracked OR clone_link IS NOT NULL)
) STRICT;

CREATE TABLE repository_folders (
    id TEXT PRIMARY KEY,
    repository_id TEXT NOT NULL REFERENCES repositories (id) ON DELETE RESTRICT,
    machine_id TEXT NOT NULL,
    resolved_path TEXT NOT NULL CHECK (octet_length(resolved_path) BETWEEN 1 AND 8192),
    held_by_agent_id TEXT,
    first_commit TEXT,
    root_commits TEXT NOT NULL DEFAULT '[]'
        CHECK (json_array_length(root_commits) <= 32 AND instr(root_commits, 'null') = 0) CHECK (json_type(root_commits) = 'array')
) STRICT;

CREATE TABLE folder_operations (
    id TEXT PRIMARY KEY,
    machine_id TEXT NOT NULL,
    request_key TEXT NOT NULL,
    kind TEXT NOT NULL,
    target_repository_id TEXT,
    command_id TEXT NOT NULL UNIQUE,
    state TEXT NOT NULL,
    reply BLOB,
    failure TEXT,
    retention_started_at TEXT,
    requested_name TEXT,
    expected_root TEXT,
    deferred_outcome TEXT,
    CONSTRAINT folder_operations_target CHECK (kind = 'add' OR target_repository_id IS NULL),
    CONSTRAINT folder_operations_kind_check CHECK (kind IN ('inspect', 'add', 'create')),
    CONSTRAINT folder_operations_state_check CHECK (state IN ('open', 'unknown', 'succeeded', 'failed')),
    CONSTRAINT folder_operations_creation_inputs CHECK (
        (kind = 'create' AND requested_name IS NOT NULL AND expected_root IS NOT NULL)
        OR (kind <> 'create' AND requested_name IS NULL AND expected_root IS NULL)
    ),
    CONSTRAINT folder_operations_deferred CHECK (
        deferred_outcome IS NULL OR (kind = 'create' AND state = 'open')
    ),
    CONSTRAINT folder_operations_creation_retention CHECK (
        kind <> 'create' OR state = 'open' OR retention_started_at IS NOT NULL
    ),
    CONSTRAINT folder_operations_result CHECK (
        (state = 'open' AND reply IS NULL AND failure IS NULL AND retention_started_at IS NULL)
        OR (state = 'unknown' AND kind = 'create' AND reply IS NULL AND failure IS NOT DISTINCT FROM 'unknown')
        OR (state = 'succeeded' AND reply IS NOT NULL AND failure IS NULL)
        OR (state = 'failed' AND reply IS NULL AND failure IS NOT NULL)
    )
) STRICT;

CREATE TABLE projects (
    id TEXT PRIMARY KEY,
    repository_id TEXT NOT NULL REFERENCES repositories (id) ON DELETE RESTRICT,
    folder_id TEXT NOT NULL,
    machine_id TEXT NOT NULL,
    lead_agent_id TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    goal TEXT NOT NULL,
    branch TEXT,
    kind TEXT CONSTRAINT projects_kind_check CHECK (kind IN ('work', 'repository')),
    merge_target TEXT CHECK (octet_length(merge_target) BETWEEN 1 AND 255),
    archived INT NOT NULL DEFAULT false CHECK (archived IN (0, 1)),
    started_by_agent_id TEXT CHECK (started_by_agent_id <> ''),
    plan_goal_id TEXT CHECK (plan_goal_id <> ''),
    read_only_folders TEXT NOT NULL DEFAULT '[]'
    CHECK (json_array_length(read_only_folders) <= 16) CHECK (json_type(read_only_folders) = 'array'),
    new_agents_machine_id TEXT,
    lead_may_plan INT NOT NULL DEFAULT 0 CHECK (lead_may_plan BETWEEN 0 AND 3),
    lead_may_plan_granted INT NOT NULL DEFAULT false CHECK (lead_may_plan_granted IN (0, 1)),
    lead_may_start INT NOT NULL DEFAULT 0 CHECK (lead_may_start BETWEEN 0 AND 3),
    lead_may_start_granted INT NOT NULL DEFAULT false CHECK (lead_may_start_granted IN (0, 1)),
    agent_review INT CHECK (agent_review IN (0, 1)),
    full_rounds INT CHECK (full_rounds BETWEEN 1 AND 20),
    stuck_points INT CHECK (stuck_points BETWEEN 1 AND 100),
    auto_merge_fix INT NOT NULL DEFAULT true CHECK (auto_merge_fix IN (0, 1)),
    remove_credits INT CHECK (remove_credits IN (0, 1)),
    github_as INT CHECK (github_as BETWEEN 1 AND 2),
    check_action TEXT,
    full_run_action TEXT,
    nightly_full_run INT NOT NULL DEFAULT true CHECK (nightly_full_run IN (0, 1)),
    deleted INT NOT NULL DEFAULT false CHECK (deleted IN (0, 1)),
    removed_machine_name TEXT,
    code TEXT NOT NULL DEFAULT '',
    CONSTRAINT projects_kind_fields CHECK (
        (kind = 'work' AND merge_target IS NOT NULL AND branch IS NOT NULL)
        OR (kind = 'repository' AND merge_target IS NULL AND plan_goal_id IS NULL)
        OR (kind IS NULL AND merge_target IS NULL AND started_by_agent_id IS NULL AND plan_goal_id IS NULL)
    ),
    CONSTRAINT projects_plan_goal FOREIGN KEY (repository_id, plan_goal_id)
        REFERENCES plan_goals (repository_id, id)
) STRICT;

CREATE TABLE folder_holds (
    start_id TEXT PRIMARY KEY CHECK (start_id <> ''),
    folder_id TEXT NOT NULL REFERENCES repository_folders (id) ON DELETE CASCADE,
    agent_id TEXT NOT NULL CHECK (agent_id <> '')
) STRICT;

CREATE TABLE repository_setups (
    repository_id TEXT PRIMARY KEY REFERENCES repositories (id) ON DELETE CASCADE,
    operation_id TEXT NOT NULL UNIQUE,
    command_id TEXT NOT NULL UNIQUE,
    machine_id TEXT NOT NULL,
    requested_name TEXT NOT NULL CHECK (octet_length(requested_name) BETWEEN 1 AND 128),
    expected_root TEXT NOT NULL CHECK (expected_root <> ''),
    state TEXT NOT NULL CHECK (state IN ('cloning', 'failed')),
    failure TEXT,
    started_at TEXT NOT NULL,
    harness TEXT CHECK (octet_length(harness) BETWEEN 1 AND 32),
    model_id TEXT,
    effort_id TEXT,
    permission_level INT CHECK (permission_level BETWEEN 1 AND 5),
    CONSTRAINT repository_setups_failure CHECK ((state = 'cloning') = (failure IS NULL)),
    CONSTRAINT repository_setups_failure_check CHECK (failure IN (
    'name_exists', 'path_not_usable', 'not_readable', 'clone_failed', 'timed_out',
    'unknown', 'not_taken', 'machine_removed', 'agent_refused', 'parent_missing', 'parent_not_writable')),
    CONSTRAINT repository_setups_agent_choice CHECK (
        (harness IS NULL) = (permission_level IS NULL)
        AND (harness IS NOT NULL OR (model_id IS NULL AND effort_id IS NULL)))
) STRICT;

CREATE TABLE project_merges (
    project_id TEXT PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    state TEXT NOT NULL CHECK (state IN ('waiting', 'merging', 'merged', 'refused', 'declined')),
    target TEXT NOT NULL CHECK (octet_length(target) BETWEEN 1 AND 255),
    message TEXT CHECK (octet_length(message) BETWEEN 1 AND 4096),
    approved INT NOT NULL DEFAULT false CHECK (approved IN (0, 1)),
    requested_at TEXT NOT NULL,
    decided_at TEXT,
    machine_id TEXT,
    operation_id TEXT UNIQUE,
    command_id TEXT UNIQUE,
    merge_commit TEXT CHECK (octet_length(merge_commit) BETWEEN 1 AND 128),
    merged_at TEXT,
    refusal INT,
    conflicted_paths TEXT NOT NULL DEFAULT '[]' CHECK (json_array_length(conflicted_paths) <= 50) CHECK (json_type(conflicted_paths) = 'array'),
    conflicted_paths_cut INT NOT NULL DEFAULT false CHECK (conflicted_paths_cut IN (0, 1)),
    decline_note TEXT CHECK (octet_length(decline_note) BETWEEN 1 AND 1024),
    local_reason TEXT NOT NULL DEFAULT '',
    local_sync TEXT NOT NULL DEFAULT '',
    delivery_phase TEXT NOT NULL DEFAULT '',
    delivery_error TEXT NOT NULL DEFAULT '',
    delivery_remote TEXT NOT NULL DEFAULT '',
    delivery_command TEXT UNIQUE,
    delivery_machine TEXT,
    delivery_next TEXT NOT NULL DEFAULT (lgtm_now()),
    github_pull BLOB,
    published_head TEXT NOT NULL DEFAULT '',
    remote_head TEXT NOT NULL DEFAULT '',
    github_merge_commit TEXT NOT NULL DEFAULT '',
    CONSTRAINT project_merges_sent CHECK (
        state <> 'merging' OR (machine_id IS NOT NULL AND operation_id IS NOT NULL AND command_id IS NOT NULL)
    ),
    CONSTRAINT project_merges_refused CHECK ((state = 'refused') = (refusal IS NOT NULL)),
    CONSTRAINT project_merges_merged CHECK ((state = 'merged') = (merged_at IS NOT NULL) AND (state = 'merged' OR merge_commit IS NULL)),
    CONSTRAINT project_merges_conflicts CHECK (
        state = 'refused' OR (json_array_length(conflicted_paths) = 0 AND NOT conflicted_paths_cut)
    ),
    CONSTRAINT project_merges_declined CHECK (state = 'declined' OR decline_note IS NULL),
    CONSTRAINT project_merges_refusal_check CHECK (refusal BETWEEN 1 AND 14)
) STRICT;

CREATE TABLE branch_log_operations (
    id TEXT PRIMARY KEY,
    machine_id TEXT NOT NULL,
    repository_id TEXT NOT NULL,
    request_key TEXT NOT NULL,
    command_id TEXT NOT NULL UNIQUE,
    state TEXT NOT NULL CHECK (state IN ('open', 'succeeded', 'failed')),
    reply BLOB,
    failure TEXT,
    CONSTRAINT branch_log_operations_result CHECK (
        (state = 'open' AND reply IS NULL AND failure IS NULL)
        OR (state = 'succeeded' AND reply IS NOT NULL AND failure IS NULL)
        OR (state = 'failed' AND reply IS NULL AND failure IS NOT NULL)
    )
) STRICT;

CREATE TABLE plan_goals (
    id TEXT NOT NULL UNIQUE,
    repository_id TEXT NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    position INTEGER PRIMARY KEY AUTOINCREMENT,
    title TEXT NOT NULL CHECK (octet_length(title) BETWEEN 1 AND 256),
    state TEXT NOT NULL CHECK (state IN ('open', 'done')),
    note TEXT CHECK (octet_length(note) BETWEEN 1 AND 512),
    updated_at TEXT NOT NULL,
    CONSTRAINT plan_goals_repository_line UNIQUE (repository_id, id)
) STRICT;

CREATE TABLE repository_identifiers (
    letters TEXT PRIMARY KEY,
    project_number INT NOT NULL DEFAULT 0 CHECK (project_number >= 0)
) STRICT;

CREATE TABLE folder_scans (
    id TEXT PRIMARY KEY,
    machine_id TEXT NOT NULL,
    command_id TEXT NOT NULL UNIQUE,
    kind TEXT NOT NULL CHECK (kind IN ('scan', 'list')),
    state TEXT NOT NULL CHECK (state IN ('open', 'succeeded', 'failed')),
    pages INT CHECK (pages > 0),
    resolved_path TEXT,
    cut INT CHECK (cut IN (0, 1)),
    failure TEXT,
    started_at TEXT NOT NULL,
    CONSTRAINT folder_scans_failure CHECK ((state = 'failed') = (failure IS NOT NULL)),
    CONSTRAINT folder_scans_first_page CHECK ((pages IS NULL) = (resolved_path IS NULL) AND (pages IS NULL) = (cut IS NULL))
) STRICT;

CREATE TABLE folder_scan_pages (
    scan_id TEXT NOT NULL REFERENCES folder_scans (id) ON DELETE CASCADE,
    page INT NOT NULL CHECK (page >= 0),
    report BLOB NOT NULL,
    PRIMARY KEY (scan_id, page)
) STRICT;

CREATE INDEX repository_folders_repository ON repository_folders (repository_id);

CREATE INDEX repository_folders_machine ON repository_folders (machine_id);

CREATE INDEX folder_operations_terminal_retention
    ON folder_operations (retention_started_at, id) WHERE state <> 'open';

CREATE INDEX projects_repository ON projects (repository_id);

CREATE UNIQUE INDEX repository_folders_holder
    ON repository_folders (held_by_agent_id) WHERE held_by_agent_id IS NOT NULL;

CREATE INDEX repository_folders_selection
    ON repository_folders (machine_id, repository_id, id);

CREATE INDEX folder_operations_removal_machine
    ON folder_operations (machine_id) WHERE state IN ('open', 'unknown');

CREATE INDEX folder_holds_folder ON folder_holds (folder_id);

CREATE UNIQUE INDEX projects_repository_agent
    ON projects (repository_id) WHERE kind = 'repository' AND NOT archived;

CREATE INDEX repository_setups_machine ON repository_setups (machine_id);

CREATE INDEX branch_log_operations_open_machine
    ON branch_log_operations (machine_id) WHERE state = 'open';

CREATE INDEX plan_goals_order ON plan_goals (repository_id, position);

CREATE INDEX projects_plan_goal ON projects (plan_goal_id) WHERE plan_goal_id IS NOT NULL;

CREATE INDEX project_merges_delivery_due ON project_merges (delivery_next, project_id)
    WHERE state = 'waiting' AND delivery_phase IN ('push', 'open', 'ready', 'check', 'merge', 'sync');

CREATE INDEX projects_machine ON projects (machine_id) WHERE NOT deleted;

CREATE UNIQUE INDEX projects_repository_code ON projects (repository_id, code)
    WHERE kind IS DISTINCT FROM 'repository';

CREATE INDEX folder_scans_started ON folder_scans (started_at);

-- A reservation outlives its repository. Try the natural pair first,
-- then its initial with A through Z, then AA through ZZ, then suffixes.
CREATE TRIGGER repository_letters AFTER INSERT ON repositories
BEGIN
    SELECT RAISE(ABORT, 'repository_letters') WHERE NEW.letters <> '';
    INSERT INTO repository_identifiers (letters)
    WITH RECURSIVE candidates(n, pair) AS (
        SELECT 0, lgtm_pair(NEW.name)
        UNION ALL
        SELECT n + 1, CASE
            WHEN n < 26 THEN substr(lgtm_pair(NEW.name), 1, 1) || char(65 + n)
            WHEN n < 702 THEN lgtm_letters(n + 1)
            ELSE lgtm_pair(NEW.name) || lgtm_letters(n - 701)
        END
        FROM candidates WHERE pair IN (SELECT letters FROM repository_identifiers)
    )
    SELECT pair FROM candidates WHERE pair NOT IN (SELECT letters FROM repository_identifiers);

    UPDATE repositories SET letters = (
        SELECT letters FROM repository_identifiers WHERE rowid = last_insert_rowid()
    ) WHERE id = NEW.id;
END;

CREATE TRIGGER repository_letters_permanent BEFORE UPDATE OF letters ON repositories
WHEN OLD.letters <> '' AND OLD.letters <> NEW.letters
BEGIN
    SELECT RAISE(ABORT, 'repository_letters_permanent');
END;

-- The repository project takes ZZZ without using an owner's project number.
CREATE TRIGGER project_code AFTER INSERT ON projects
BEGIN
    SELECT RAISE(ABORT, 'project_code') WHERE NEW.code <> '';
    UPDATE repository_identifiers SET project_number = project_number + 1
        WHERE NEW.kind IS NOT 'repository'
        AND letters = (SELECT letters FROM repositories WHERE id = NEW.repository_id);
    UPDATE projects SET code = CASE WHEN NEW.kind = 'repository' THEN 'ZZZ' ELSE (
        SELECT lgtm_letters((project_number - 1) / 99 + 1) || printf('%02d', (project_number - 1) % 99 + 1)
        FROM repository_identifiers JOIN repositories USING (letters)
        WHERE repositories.id = NEW.repository_id
    ) END WHERE id = NEW.id;
END;

CREATE TRIGGER project_code_permanent BEFORE UPDATE OF repository_id, code ON projects
WHEN OLD.repository_id <> NEW.repository_id OR (OLD.code <> '' AND OLD.code <> NEW.code)
BEGIN
    SELECT RAISE(ABORT, 'project_code_permanent');
END;

-- Only the optional half of the composite foreign key is cleared.
CREATE TRIGGER projects_clear_plan_goal BEFORE DELETE ON plan_goals
BEGIN
    UPDATE projects SET plan_goal_id = NULL WHERE plan_goal_id = OLD.id;
END;
