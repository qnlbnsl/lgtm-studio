-- Sprint 9: the owner sees the agents that a restart of the client ended.
-- The server time at which a restart of the client ended the agent: the server failed it with
-- "client restarted", or its start failed with "start interrupted". A resume clears it.
ALTER TABLE agents ADD COLUMN lost_at timestamptz;
