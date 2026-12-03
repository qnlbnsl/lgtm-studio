ALTER TABLE github_accounts
    ADD COLUMN user_id bigint CHECK (user_id > 0),
    ADD COLUMN kind text NOT NULL DEFAULT 'personal' CHECK (kind IN ('personal', 'organization')),
    ADD COLUMN via text NOT NULL DEFAULT 'token' CHECK (via IN ('app', 'token')),
    DROP CONSTRAINT github_accounts_pkey,
    ADD PRIMARY KEY (login_key, via);

CREATE TABLE github_apps (
    app_id bigint PRIMARY KEY CHECK (app_id > 0),
    login_key text NOT NULL,
    via text GENERATED ALWAYS AS ('app') STORED,
    slug text NOT NULL,
    client_id text NOT NULL,
    bot_user_id bigint NOT NULL CHECK (bot_user_id > 0),
    installation_id bigint UNIQUE CHECK (installation_id > 0),
    all_repositories boolean NOT NULL DEFAULT false,
    repository_count integer NOT NULL DEFAULT 0 CHECK (repository_count >= 0),
    owner_authorized boolean NOT NULL DEFAULT false,
    owner_login text,
    owner_user_id bigint CHECK (owner_user_id > 0),
    created_at timestamptz NOT NULL,
    UNIQUE (login_key),
    FOREIGN KEY (login_key, via) REFERENCES github_accounts (login_key, via) ON DELETE CASCADE
);

CREATE TABLE github_app_states (
    digest bytea PRIMARY KEY CHECK (octet_length(digest) = 32),
    organization text NOT NULL DEFAULT '',
    expires_at timestamptz NOT NULL,
    app_id bigint REFERENCES github_apps (app_id) ON DELETE CASCADE
);

CREATE INDEX github_app_states_expiry ON github_app_states (expires_at);
