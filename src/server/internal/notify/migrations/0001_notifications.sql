-- Stage 2, part 9, sprint E: the notifications that leave the server through ntfy, and the one
-- record of their settings.

-- The settings are the encoded lgtm.v1.NotificationSettings without the revision, which has a
-- column of its own. A record that was never saved is NULL and holds the defaults. The token of
-- ntfy is in OpenBao, and the record keeps only whether it is set.
CREATE TABLE notification_settings (
    id smallint PRIMARY KEY CHECK (id = 1),
    revision bigint NOT NULL CHECK (revision >= 1),
    settings bytea
);

INSERT INTO notification_settings (id, revision, settings) VALUES (1, 1, NULL);

-- One notification of one source record. The event and the source make it unique, so each source
-- record makes at most one notification. The state is numbered as lgtm.v1.DeliveryState.
CREATE TABLE notifications (
    id text PRIMARY KEY,
    event smallint NOT NULL CHECK (event BETWEEN 1 AND 7),
    source_id text NOT NULL CHECK (octet_length(source_id) BETWEEN 1 AND 512),
    -- The key of the source record in the change feed, which tells whether its work is still open.
    source_key text NOT NULL CHECK (octet_length(source_key) BETWEEN 1 AND 512),
    title text NOT NULL CHECK (octet_length(title) BETWEEN 1 AND 256),
    route text NOT NULL CHECK (octet_length(route) BETWEEN 1 AND 1024),
    created_at timestamptz NOT NULL,
    read boolean NOT NULL DEFAULT false,
    state smallint NOT NULL CHECK (state BETWEEN 1 AND 5),
    -- An active notification still has work to do: a pending one waits for its attempt, and a held
    -- one waits for the end of quiet hours.
    active boolean NOT NULL,
    next_attempt_at timestamptz,
    -- The automatic tries that are left after a failed attempt.
    retries_left smallint NOT NULL DEFAULT 1 CHECK (retries_left >= 0),
    CONSTRAINT notifications_source UNIQUE (event, source_id),
    CONSTRAINT notifications_pending CHECK ((state = 1) = (next_attempt_at IS NOT NULL)),
    CONSTRAINT notifications_active CHECK (NOT active OR state IN (1, 3))
);

CREATE INDEX notifications_newest ON notifications (created_at DESC, id DESC);
CREATE INDEX notifications_due ON notifications (next_attempt_at) WHERE active AND state = 1;
CREATE INDEX notifications_held ON notifications (created_at, id) WHERE active AND state = 3;

-- The attempts and the holds of a notification, in order. The carrier is numbered as
-- lgtm.v1.NotifyCarrier and the state as lgtm.v1.DeliveryState.
CREATE TABLE notification_deliveries (
    notification_id text NOT NULL REFERENCES notifications (id) ON DELETE CASCADE,
    number integer NOT NULL CHECK (number > 0),
    carrier smallint NOT NULL CHECK (carrier >= 1),
    state smallint NOT NULL CHECK (state BETWEEN 1 AND 5),
    reason text NOT NULL DEFAULT '' CHECK (octet_length(reason) <= 512),
    at timestamptz NOT NULL,
    PRIMARY KEY (notification_id, number)
);
