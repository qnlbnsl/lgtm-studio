-- Stage 2, part 9, sprint B: the one record of the service's settings. The record is the encoded
-- lgtm.v1.ServiceSettings without its revision, which has a column of its own. An empty record
-- holds the defaults. A change names the revision it was made on.
CREATE TABLE service_settings (
    id smallint PRIMARY KEY CHECK (id = 1),
    revision bigint NOT NULL CHECK (revision >= 1),
    settings bytea NOT NULL
);

INSERT INTO service_settings (id, revision, settings) VALUES (1, 1, '\x');
