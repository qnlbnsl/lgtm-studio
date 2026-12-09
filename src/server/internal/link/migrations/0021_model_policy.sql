-- Each stream independently negotiates both launch-policy transports.
ALTER TABLE link_connections ADD COLUMN start_agent_policy_version integer NOT NULL DEFAULT 0;
ALTER TABLE link_connections ADD COLUMN generate_text_policy_version integer NOT NULL DEFAULT 0;
