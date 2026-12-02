-- Stage 1, review of the Agents part: a newer level change replaces a SetLevel that the runner may
-- already have applied. The level ceiling is the highest mode that such a replaced command may have
-- given the session, and the previous command is the one that the newest request replaced. A done
-- settlement of the previous command makes the session's mode known again and clears both. Both
-- are cleared with the requested level.
ALTER TABLE agents
    ADD COLUMN level_ceiling integer,
    ADD COLUMN level_previous_command_id text;
ALTER TABLE agents ADD CONSTRAINT agents_level_ceiling CHECK (
    (level_ceiling IS NULL) = (level_previous_command_id IS NULL)
    AND (level_ceiling IS NULL OR (requested_level IS NOT NULL AND level_ceiling BETWEEN 1 AND 5))
    AND (level_previous_command_id IS NULL OR level_previous_command_id <> '')
);

-- Stage 1, review of the Agents part: a message that waited when the machine restarted, and that
-- does not fit into the opening message of the automatic resume, is sent again as a message of its
-- own once the resumed agent can receive it. It waits in the queue of notices with its origin. For
-- the origins agent and notice, worker_id names the agent that the message came from or is about.
ALTER TABLE agent_waiting_notices ALTER COLUMN worker_id DROP NOT NULL;
ALTER TABLE agent_waiting_notices ADD COLUMN origin text NOT NULL DEFAULT 'notice';
ALTER TABLE agent_waiting_notices ADD CONSTRAINT agent_waiting_notices_origin CHECK (
    origin IN ('owner', 'lgtm_studio', 'agent', 'notice')
    AND (origin IN ('agent', 'notice')) = (worker_id IS NOT NULL)
);
