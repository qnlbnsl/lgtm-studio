-- Run with psql and the import project's identifier in the variable project_id.
-- Save the results before removing the project. No messages or source files are read.
\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = '5s';
SET LOCAL TIME ZONE 'UTC';

SELECT now() AS sampled_at, p.import_start_commit AS source_revision,
       p.import_session_number AS session, p.import_status AS status,
       o.setup_policy, o.testing, p.import_extras::json->>'agents' AS agent_setting,
       first_run.started_at, now() - first_run.started_at AS age_at_sample
FROM projects p
JOIN import_options o ON o.project_id = p.id
JOIN LATERAL (
    SELECT min(started_at) AS started_at FROM workflow_runs
    WHERE project_id = p.id AND workflow_id = 'repository-import'
) first_run ON true
WHERE p.kind = 'import' AND p.id = :'project_id';

SELECT count(*) AS deliverables, count(*) FILTER (WHERE phase_id = 'done') AS done
FROM sprints WHERE project_id = :'project_id';

-- Use task numbers within each deliverable. A repair never resets the first assignment.
SELECT s.number AS deliverable, t.number AS task, t.kind, t.state, t.verdict,
       t.created_at, min(e.at) FILTER (WHERE e.kind IN (3, 4)) AS first_assigned,
       min(e.at) FILTER (WHERE e.kind IN (3, 4)) - t.created_at AS time_to_assignment,
       min(e.at) FILTER (WHERE e.kind = 5) AS first_finish,
       min(e.at) FILTER (WHERE e.kind = 8) AS first_reviewed
FROM tasks t JOIN sprints s ON s.id = t.sprint_id
LEFT JOIN task_events e ON e.task_id = t.id
WHERE t.project_id = :'project_id'
GROUP BY s.number, t.id ORDER BY s.number, t.number;

SELECT kind, state, verdict, count(*) AS tasks
FROM tasks WHERE project_id = :'project_id' GROUP BY kind, state, verdict ORDER BY 1, 2, 3;

SELECT min(started_at) AS earliest_retained_start,
       count(*) FILTER (WHERE state = 'running') AS running,
       count(*) FILTER (WHERE state = 'failed') AS failed,
       count(*) FILTER (WHERE state = 'failed' AND error = 'The port is in use.') AS port_conflicts
FROM previews WHERE project_id = :'project_id';

SELECT CASE WHEN component_name <> '' THEN 'component' ELSE 'screen' END AS category,
       count(*) AS declared, count(*) FILTER (WHERE node_id <> '') AS drawn,
       count(*) FILTER (WHERE checked AND placement_ok AND interaction_ok AND visual_ok) AS checks_passed
FROM ui_items WHERE inventory_project = :'project_id' GROUP BY 1 ORDER BY 1;

SELECT count(*) AS turns, count(*) FILTER (WHERE has_counts) AS measured_turns,
       sum(tokens) FILTER (WHERE has_counts) AS reported_tokens
FROM usage_turns WHERE project_id = :'project_id';

SELECT count(*) FILTER (WHERE open) AS open_requests,
       count(*) FILTER (WHERE closed_at IS NOT NULL) AS closed_requests
FROM requests WHERE project_id = :'project_id';
COMMIT;
