-- The accepted proposal is immutable. The Board keeps revisions of its requirements.
ALTER TABLE projects ADD COLUMN import_source_agent_id text;
ALTER TABLE projects ADD COLUMN import_request_id text;
ALTER TABLE projects ADD COLUMN import_deliverables text NOT NULL DEFAULT '[]';
CREATE UNIQUE INDEX projects_one_import_request ON projects(import_request_id) WHERE import_request_id IS NOT NULL;
CREATE UNIQUE INDEX projects_one_import_per_source ON projects(import_source_agent_id) WHERE import_source_agent_id IS NOT NULL;
ALTER TABLE repository_imports ADD COLUMN proposal_id text;
