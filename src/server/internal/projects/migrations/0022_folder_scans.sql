-- The folder scans and folder lists of the guided first run of 2026-12-07. A call of ScanFolders
-- or ListFolders stores one row for each command, waits for every page of the report, answers, and
-- removes its rows. A row that a call left behind is removed after an hour by a later call.
CREATE TABLE folder_scans (
    id text PRIMARY KEY,
    machine_id text NOT NULL,
    command_id text NOT NULL UNIQUE,
    kind text NOT NULL CHECK (kind IN ('scan', 'list')),
    state text NOT NULL CHECK (state IN ('open', 'succeeded', 'failed')),
    pages integer CHECK (pages > 0),
    resolved_path text,
    cut boolean,
    failure text,
    started_at timestamptz NOT NULL,
    CONSTRAINT folder_scans_failure CHECK ((state = 'failed') = (failure IS NOT NULL)),
    CONSTRAINT folder_scans_first_page CHECK ((pages IS NULL) = (resolved_path IS NULL) AND (pages IS NULL) = (cut IS NULL))
);

CREATE INDEX folder_scans_started ON folder_scans (started_at);

-- One page of a scan's report as the machine sent it. A page holds no secret.
CREATE TABLE folder_scan_pages (
    scan_id text NOT NULL REFERENCES folder_scans (id) ON DELETE CASCADE,
    page integer NOT NULL CHECK (page >= 0),
    report bytea NOT NULL,
    PRIMARY KEY (scan_id, page)
);
