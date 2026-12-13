CREATE TABLE service_settings (
    id INT PRIMARY KEY CHECK (id = 1),
    revision INT NOT NULL CHECK (revision >= 1),
    settings BLOB NOT NULL
) STRICT;

CREATE TABLE website_access (
    id INT PRIMARY KEY CHECK (id = 1),
    enabled INT NOT NULL CHECK (enabled IN (0, 1)),
    port INT NOT NULL CHECK (port BETWEEN 1 AND 65535),
    failed_revision INT
) STRICT;

INSERT INTO service_settings (id, revision, settings) VALUES (1, 1, X'');
