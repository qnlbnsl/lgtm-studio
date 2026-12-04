CREATE TABLE website_access (
    id integer PRIMARY KEY CHECK (id = 1),
    enabled boolean NOT NULL,
    port integer NOT NULL CHECK (port BETWEEN 1 AND 65535),
    failed_revision bigint
);
