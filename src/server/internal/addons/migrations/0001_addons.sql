-- There is one Studio owner. The row serializes changes to the catalog and layouts.
CREATE TABLE studio_addons (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    revision BIGINT NOT NULL,
    catalog BYTEA,
    centers BYTEA,
    private_state BYTEA
);
INSERT INTO studio_addons (id, revision) VALUES (1, 0);
