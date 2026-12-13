CREATE TABLE github_accounts (
    login_key TEXT NOT NULL CHECK (login_key <> '' AND login_key = lower(login_key)),
    login TEXT NOT NULL CHECK (lower(login) = login_key),
    connected_at TEXT NOT NULL,
    refused INT NOT NULL DEFAULT false CHECK (refused IN (0, 1)),
    user_id INT CHECK (user_id > 0),
    kind TEXT NOT NULL DEFAULT 'personal' CHECK (kind IN ('personal', 'organization')),
    via TEXT NOT NULL DEFAULT 'token',
    PRIMARY KEY (login_key, via),
    CONSTRAINT github_accounts_via_check CHECK (via IN ('app', 'token', 'sign_in'))
) STRICT;

CREATE TABLE github_apps (
    app_id INT PRIMARY KEY CHECK (app_id > 0),
    login_key TEXT NOT NULL,
    via TEXT GENERATED ALWAYS AS ('app') STORED,
    slug TEXT NOT NULL,
    client_id TEXT NOT NULL,
    bot_user_id INT NOT NULL CHECK (bot_user_id > 0),
    installation_id INT UNIQUE CHECK (installation_id > 0),
    all_repositories INT NOT NULL DEFAULT false CHECK (all_repositories IN (0, 1)),
    repository_count INT NOT NULL DEFAULT 0 CHECK (repository_count >= 0),
    owner_authorized INT NOT NULL DEFAULT false CHECK (owner_authorized IN (0, 1)),
    owner_login TEXT,
    owner_user_id INT CHECK (owner_user_id > 0),
    created_at TEXT NOT NULL,
    UNIQUE (login_key),
    FOREIGN KEY (login_key, via) REFERENCES github_accounts (login_key, via) ON DELETE CASCADE
) STRICT;

CREATE TABLE github_app_states (
    digest BLOB PRIMARY KEY CHECK (octet_length(digest) = 32),
    organization TEXT NOT NULL DEFAULT '',
    expires_at TEXT NOT NULL,
    app_id INT REFERENCES github_apps (app_id) ON DELETE CASCADE
) STRICT;

CREATE TABLE github_sign_ins (
    login_key TEXT PRIMARY KEY,
    via TEXT GENERATED ALWAYS AS ('sign_in') STORED,
    author_name TEXT NOT NULL CHECK (octet_length(author_name) BETWEEN 1 AND 256),
    author_email TEXT NOT NULL CHECK (octet_length(author_email) BETWEEN 3 AND 254),
    installations_refreshed_at TEXT,
    FOREIGN KEY (login_key, via) REFERENCES github_accounts (login_key, via) ON DELETE CASCADE
) STRICT;

CREATE TABLE github_sign_in_installations (
    installation_id INT PRIMARY KEY CHECK (installation_id > 0),
    login_key TEXT NOT NULL REFERENCES github_sign_ins (login_key) ON DELETE CASCADE,
    account_login TEXT NOT NULL,
    account_key TEXT NOT NULL CHECK (account_key <> '' AND account_key = lower(account_login)),
    kind TEXT NOT NULL CHECK (kind IN ('personal', 'organization')),
    all_repositories INT NOT NULL CHECK (all_repositories IN (0, 1)),
    repository_count INT NOT NULL CHECK (repository_count >= 0),
    repositories TEXT NOT NULL DEFAULT '[]' CHECK (json_type(repositories) = 'array')
) STRICT;

CREATE TABLE github_signing_keys (
    machine_id TEXT NOT NULL,
    login_key TEXT NOT NULL REFERENCES github_sign_ins (login_key) ON DELETE CASCADE,
    command_id TEXT,
    asked_at TEXT NOT NULL,
    public_key TEXT CHECK (octet_length(public_key) <= 1024),
    registered_at TEXT,
    attempted_at TEXT,
    github_key_id INT CHECK (github_key_id > 0),
    PRIMARY KEY (machine_id, login_key),
    CONSTRAINT github_signing_keys_registered CHECK (registered_at IS NULL OR public_key IS NOT NULL),
    CONSTRAINT github_signing_keys_identified CHECK (github_key_id IS NULL OR registered_at IS NOT NULL)
) STRICT;

CREATE INDEX github_app_states_expiry ON github_app_states (expires_at);

CREATE INDEX github_sign_in_installations_account ON github_sign_in_installations (account_key);
