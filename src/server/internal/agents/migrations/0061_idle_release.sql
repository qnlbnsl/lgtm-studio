-- An idle agent can give its process back and keep its session, its folder and its place (idle_release.go).
-- idle_release is NULL while the agent has its process, 'releasing' until the machine reports the end of
-- that process, 'released' without one, and 'waking' while the next start of the session is on its way.
ALTER TABLE agents ADD COLUMN idle_release text CHECK (idle_release IN ('releasing', 'released', 'waking'));
-- The stop that the release sent, until it settles without a result.
ALTER TABLE agents ADD COLUMN idle_stop_id text;
-- What the agent does after it has its process again, when no message waits for it.
ALTER TABLE agents ADD COLUMN idle_next text CHECK (idle_next IN ('compact', 'report', 'report_and_stop'));
-- Whether the harness of the current start said that it can continue a session.
ALTER TABLE agents ADD COLUMN can_resume_session boolean NOT NULL DEFAULT false;
-- A message that was never sent, because its agent had no process. It is no possible repeat.
ALTER TABLE agent_waiting_messages ADD COLUMN unsent boolean NOT NULL DEFAULT false;
-- When the agent got its latest process back. The deadline of that start counts from here.
ALTER TABLE agents ADD COLUMN idle_woken_at timestamptz;
-- A long turn can finish long after its last output. Count the quiet time from its end.
ALTER TABLE agents ADD COLUMN idle_since timestamptz;
-- The verified start to return to if this wake ends before an observation.
ALTER TABLE agents ADD COLUMN idle_previous_start text;
