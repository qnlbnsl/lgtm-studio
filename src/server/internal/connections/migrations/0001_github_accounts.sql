-- The GitHub accounts that the owner connected. The token of each account is kept in OpenBao,
-- never in this table. The key is the login in lower case, because GitHub compares logins
-- without case.
CREATE TABLE github_accounts (
    login_key text PRIMARY KEY CHECK (login_key <> '' AND login_key = lower(login_key)),
    login text NOT NULL CHECK (lower(login) = login_key),
    connected_at timestamptz NOT NULL,
    refused boolean NOT NULL DEFAULT false
);
