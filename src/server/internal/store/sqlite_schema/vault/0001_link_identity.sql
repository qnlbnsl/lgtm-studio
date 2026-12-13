CREATE TABLE server_link_identity (
    singleton INT PRIMARY KEY CHECK (singleton) CHECK (singleton IN (0, 1)),
    fingerprint TEXT NOT NULL CHECK (fingerprint REGEXP '^[0-9a-f]{64}$')
) STRICT;
