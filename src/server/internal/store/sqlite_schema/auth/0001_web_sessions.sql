CREATE TABLE web_sessions (
    verifier BLOB PRIMARY KEY CHECK (octet_length(verifier) = 32),
    created_at TEXT NOT NULL CHECK (julianday(created_at) IS NOT NULL),
    password_salt BLOB NOT NULL CHECK (octet_length(password_salt) = 16),
    password_binding BLOB NOT NULL CHECK (octet_length(password_binding) = 32)
) STRICT;
