-- The person's sign-in through the device flow of the shared LGTM Studio GitHub App, as the owner
-- decided on 2026-12-07. The access token and the refresh token are kept in OpenBao, never in these
-- tables. The server holds at most one sign-in.
ALTER TABLE github_accounts
    DROP CONSTRAINT github_accounts_via_check,
    ADD CONSTRAINT github_accounts_via_check CHECK (via IN ('app', 'token', 'sign_in'));

-- The author that Studio's commits carry while the sign-in covers a repository: the person's name
-- on GitHub, or the login, and a verified address from GET /user/emails, or the no-reply address.
CREATE TABLE github_sign_ins (
    login_key text PRIMARY KEY,
    via text GENERATED ALWAYS AS ('sign_in') STORED,
    author_name text NOT NULL CHECK (octet_length(author_name) BETWEEN 1 AND 256),
    author_email text NOT NULL CHECK (octet_length(author_email) BETWEEN 3 AND 254),
    installations_refreshed_at timestamptz,
    FOREIGN KEY (login_key, via) REFERENCES github_accounts (login_key, via) ON DELETE CASCADE
);

-- The installations of the shared App that the sign-in reaches, as GitHub last listed them. The
-- names of the repositories of an installation with selected repositories are kept in lower case,
-- so that a start of an agent can tell, without asking GitHub, whether the sign-in covers its
-- repository. An installation of every repository keeps no names.
CREATE TABLE github_sign_in_installations (
    installation_id bigint PRIMARY KEY CHECK (installation_id > 0),
    login_key text NOT NULL REFERENCES github_sign_ins (login_key) ON DELETE CASCADE,
    account_login text NOT NULL,
    account_key text NOT NULL CHECK (account_key <> '' AND account_key = lower(account_login)),
    kind text NOT NULL CHECK (kind IN ('personal', 'organization')),
    all_repositories boolean NOT NULL,
    repository_count integer NOT NULL CHECK (repository_count >= 0),
    repositories text[] NOT NULL DEFAULT '{}'
);

CREATE INDEX github_sign_in_installations_account ON github_sign_in_installations (account_key);

-- The SSH signing key of each machine for the sign-in. A row without a public key waits for the
-- answer to MakeSigningKey, which the server asked for at asked_at, and a row with a key and no
-- registration time waits for its registration on GitHub.
CREATE TABLE github_signing_keys (
    machine_id text NOT NULL,
    login_key text NOT NULL REFERENCES github_sign_ins (login_key) ON DELETE CASCADE,
    command_id text,
    asked_at timestamptz NOT NULL,
    public_key text CHECK (octet_length(public_key) <= 1024),
    registered_at timestamptz,
    attempted_at timestamptz,
    PRIMARY KEY (machine_id, login_key),
    CONSTRAINT github_signing_keys_registered CHECK (registered_at IS NULL OR public_key IS NOT NULL)
);
