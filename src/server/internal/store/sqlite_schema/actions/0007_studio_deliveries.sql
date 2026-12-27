-- Capture approval identities at event time. Withdrawal discards unstarted deliveries.
CREATE TABLE studio_deliveries (
    event_key text NOT NULL REFERENCES action_triggers(key) ON DELETE CASCADE,
    subscription_id text NOT NULL REFERENCES studio_action_triggers(id) ON DELETE CASCADE,
    project_id text NOT NULL,
    PRIMARY KEY (event_key, subscription_id)
) STRICT;
