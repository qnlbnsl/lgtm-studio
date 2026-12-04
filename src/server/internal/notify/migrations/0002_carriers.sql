-- Each carrier owns its queue state. The existing attempts remain available in their original order.
ALTER TABLE notifications DROP CONSTRAINT notifications_event_check,
    ADD CONSTRAINT notifications_event_check CHECK (event BETWEEN 1 AND 8);

ALTER TABLE notification_deliveries DROP CONSTRAINT notification_deliveries_state_check,
    ADD CONSTRAINT notification_deliveries_state_check CHECK (state BETWEEN 1 AND 6);
CREATE SEQUENCE notification_attempt_number;
SELECT setval('notification_attempt_number', coalesce(max(number), 0) + 1, false) FROM notification_deliveries;
ALTER TABLE notification_deliveries ALTER COLUMN number TYPE bigint,
    ALTER COLUMN number SET DEFAULT nextval('notification_attempt_number');
ALTER SEQUENCE notification_attempt_number OWNED BY notification_deliveries.number;

CREATE TABLE notification_carriers (
    notification_id text NOT NULL REFERENCES notifications (id) ON DELETE CASCADE,
    carrier smallint NOT NULL CHECK (carrier IN (1, 2)),
    state smallint NOT NULL CHECK (state BETWEEN 1 AND 6),
    reason text NOT NULL DEFAULT '' CHECK (octet_length(reason) <= 512),
    at timestamptz NOT NULL,
    active boolean NOT NULL,
    next_attempt_at timestamptz,
    claimed_until timestamptz,
    retries_left smallint NOT NULL DEFAULT 1 CHECK (retries_left >= 0),
    PRIMARY KEY (notification_id, carrier),
    CHECK (NOT active OR state IN (1, 3)),
    CHECK ((state = 1) = (next_attempt_at IS NOT NULL)),
    CHECK (claimed_until IS NULL OR (active AND state = 1))
);

INSERT INTO notification_carriers (notification_id, carrier, state, reason, at, active, next_attempt_at, retries_left)
SELECT n.id, 1, n.state, coalesce(d.reason, ''), coalesce(d.at, n.created_at), n.active, n.next_attempt_at, n.retries_left
FROM notifications n
LEFT JOIN LATERAL (
    SELECT reason, at FROM notification_deliveries WHERE notification_id = n.id ORDER BY number DESC LIMIT 1
) d ON true
WHERE n.state <> 5 OR d.at IS NOT NULL;

ALTER TABLE notifications DROP COLUMN state, DROP COLUMN active,
    DROP COLUMN next_attempt_at, DROP COLUMN retries_left;

CREATE INDEX notification_carriers_due ON notification_carriers (next_attempt_at)
    WHERE active AND state = 1 AND claimed_until IS NULL;
CREATE INDEX notification_carriers_held ON notification_carriers (at) WHERE active AND state = 3;
CREATE INDEX notification_carriers_claimed ON notification_carriers (claimed_until) WHERE claimed_until IS NOT NULL;
