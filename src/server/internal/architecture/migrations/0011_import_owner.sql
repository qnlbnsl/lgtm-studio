-- A reused graph only references a finished job. The old scheduler
-- assigned working exclusively to jobs created by the import.
ALTER TABLE architecture_jobs ADD COLUMN import_project text NOT NULL DEFAULT '';
UPDATE architecture_jobs SET import_project=coalesce((
    SELECT d.project_id FROM import_discovery d JOIN projects p ON p.id=d.project_id
    WHERE d.part='architecture' AND d.state='working' AND d.job_id=architecture_jobs.id
    AND p.repository_id=architecture_jobs.repository_id LIMIT 1
),'') WHERE state=1;
