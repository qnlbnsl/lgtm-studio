-- A start can open with messages that waited for it. Each row names the opening item that carries it,
-- until the machine confirms that item.
ALTER TABLE agent_waiting_messages ADD COLUMN opening bigint;
