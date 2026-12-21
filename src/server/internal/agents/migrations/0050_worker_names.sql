-- A worker's identifier owns its history. The label identifies a live position
-- under one lead, and can be used again once the previous session has ended.
DROP INDEX agents_project_name;
CREATE UNIQUE INDEX agents_project_name ON agents (project_id,name)
 WHERE role NOT IN ('builder','reviewer','test_writer');
CREATE UNIQUE INDEX agents_live_worker_name ON agents (started_by_agent_id,name)
 WHERE role IN ('builder','reviewer','test_writer') AND state NOT IN ('failed','stopped');
