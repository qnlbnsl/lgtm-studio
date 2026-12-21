-- Queue completed workers for a normal stop after their last turn. Preserve the
-- assignment, verdict and conversation independently of process lifetime.
CREATE TABLE worker_retirements (
    agent_id text PRIMARY KEY REFERENCES agents(id) ON DELETE CASCADE
);
INSERT INTO worker_retirements
 SELECT DISTINCT a.id FROM agents a JOIN tasks t ON t.completed_by_agent_id=a.id
 WHERE a.state='idle' AND a.role IN ('builder','test_writer','reviewer')
 AND t.state='done' AND NOT EXISTS (SELECT 1 FROM tasks h WHERE h.holder_agent_id=a.id);
-- An integrated submission has no task. Keep its reviewer through one repair.
ALTER TABLE sprints ADD COLUMN repair_reviewer_id text REFERENCES agents(id) ON DELETE SET NULL;
