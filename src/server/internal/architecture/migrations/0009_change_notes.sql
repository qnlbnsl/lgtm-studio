-- The notes of changed cards, from the parity work of 2026-12-19. The dedicated agent writes one
-- note for each card that changed through a task of a team, and the server checks it. A note
-- belongs to one graph, because the recent work of a graph compares it with the graph before it.
-- It names the task through which its card changed, so that it applies only while that task
-- explains the change.
CREATE TABLE architecture_change_notes (
    repository_id text NOT NULL REFERENCES repositories (id) ON DELETE CASCADE,
    graph_id text NOT NULL,
    item text NOT NULL,
    task_id text NOT NULL,
    note text NOT NULL,
    job_id text NOT NULL DEFAULT '',
    saved_at timestamptz NOT NULL,
    PRIMARY KEY (graph_id, item)
);
CREATE INDEX architecture_change_notes_repository ON architecture_change_notes (repository_id, graph_id);

-- How far a describing job got with the notes, and how many times the agent was asked for notes
-- after the descriptions were complete. The notes never hold a job longer than that bound. Each
-- statement adds one column, because the local SQLite store accepts one column for each statement.
ALTER TABLE architecture_jobs ADD COLUMN notes_done bigint NOT NULL DEFAULT 0;
ALTER TABLE architecture_jobs ADD COLUMN notes_required bigint NOT NULL DEFAULT 0;
ALTER TABLE architecture_jobs ADD COLUMN note_rounds bigint NOT NULL DEFAULT 0;
