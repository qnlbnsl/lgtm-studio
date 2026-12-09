-- Withdrawing model completion credit can block an already released task or an unclaimed dependent.
ALTER TABLE tasks DROP CONSTRAINT tasks_holder;
ALTER TABLE tasks ADD CONSTRAINT tasks_holder CHECK (
 (state IN ('claimed','review') AND holder_agent_id IS NOT NULL)
 OR state='blocked'
 OR (state IN ('queued','done','dropped') AND holder_agent_id IS NULL)
);
