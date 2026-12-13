-- The chat's parent is the repository agent that shared its checkout.
-- Move only notices about leads started by that chat. Keep queued messages,
-- including owner replies and direct agent messages, with their addressee.
UPDATE agent_waiting_notices AS n
SET lead_id = parent.id, machine_id = parent.machine_id
FROM agents AS child
JOIN agents AS chat ON chat.id = child.started_by_agent_id
JOIN agents AS parent ON parent.id = chat.started_by_agent_id
WHERE n.origin = 'notice' AND n.worker_id = child.id AND n.lead_id = chat.id
    AND child.role = 'lead' AND chat.role = 'repository_chat'
    AND parent.role = 'lead' AND parent.project_id = chat.project_id;

-- Future changes of a project lead report to the same repository agent,
-- including when the initiating chat has already retired.
UPDATE agents AS child SET started_by_agent_id = parent.id
FROM agents AS chat JOIN agents AS parent ON parent.id = chat.started_by_agent_id
WHERE child.started_by_agent_id = chat.id AND child.role = 'lead'
    AND chat.role = 'repository_chat' AND parent.role = 'lead'
    AND parent.project_id = chat.project_id;
