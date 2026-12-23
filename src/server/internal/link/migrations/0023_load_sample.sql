-- The time of the last heartbeat with a load. Other reports move last_heard_at and carry no load.
ALTER TABLE link_connections ADD COLUMN load_at timestamptz;
