-- Sprint 9: the owner sees the agents that a restart of the runner ended.
-- The server time at which a restart of the runner ended the agent: the server failed it with
-- "runner restarted", or its start failed with "start interrupted". A resume clears it.
ALTER TABLE agents ADD COLUMN lost_at timestamptz;
