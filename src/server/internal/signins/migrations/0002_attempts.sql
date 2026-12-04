-- The sign-in attempts of a machine. Stage 2, part 6, rules 50 to 58, 63, 64 and 66 to 68.
-- An attempt holds no secret and no output: the output of its sign-in program is kept in the
-- server's memory only (rule 74), and the secret it produces goes to OpenBao.
CREATE TABLE sign_in_attempts (
    id text PRIMARY KEY CHECK (id ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'),
    sign_in_id text NOT NULL REFERENCES sign_ins (id) ON DELETE CASCADE,
    machine_id text NOT NULL CHECK (machine_id <> ''),
    method text NOT NULL CHECK (method IN ('terminal', 'existing_folder', 'device_code')),
    state text NOT NULL CHECK (state IN ('starting', 'waiting_for_owner', 'signed_in', 'expired', 'cancelled', 'failed')),
    -- True once the machine stored the sign-in with PutSignIn and this attempt.
    stored boolean NOT NULL DEFAULT false,
    started_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    ended_at timestamptz,
    -- A failed attempt may carry a screened diagnostic from the vendor.
    error_message text NOT NULL DEFAULT '' CHECK (octet_length(error_message) <= 1024 AND (state = 'failed' OR error_message = '')),
    CHECK ((state IN ('starting', 'waiting_for_owner')) = (ended_at IS NULL))
);

-- A sign-in has at most one attempt that has not ended.
CREATE UNIQUE INDEX sign_in_attempts_open ON sign_in_attempts (sign_in_id) WHERE ended_at IS NULL;
CREATE INDEX sign_in_attempts_machine ON sign_in_attempts (machine_id);
