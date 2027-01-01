-- A switch closes admission while existing imports finish under their current epoch.
CREATE TABLE import_admission (
    id integer PRIMARY KEY CHECK (id = 1),
    epoch bigint NOT NULL CHECK (epoch > 0),
    draining boolean NOT NULL
);
INSERT INTO import_admission (id, epoch, draining) VALUES (1, 1, false);
ALTER TABLE projects ADD COLUMN import_epoch bigint NOT NULL DEFAULT 1 CHECK (import_epoch > 0);

-- An assignment belongs to one lead checkout. Operations share its lease.
CREATE TABLE import_assignments (
    project_id text PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    assignment_id text NOT NULL UNIQUE,
    owner_key text NOT NULL,
    scope_revision text NOT NULL,
    checkout_generation bigint NOT NULL CHECK (checkout_generation > 0),
    lease_generation bigint NOT NULL CHECK (lease_generation > 0),
    expires_ms bigint NOT NULL
);
CREATE TABLE import_operations (
    project_id text NOT NULL REFERENCES import_assignments(project_id) ON DELETE CASCADE,
    operation_id text NOT NULL,
    lease_generation bigint NOT NULL CHECK (lease_generation > 0),
    expires_ms bigint NOT NULL,
    request bytea NOT NULL,
    plan_digest bytea,
    receipt bytea,
    PRIMARY KEY (project_id, operation_id),
    CHECK ((plan_digest IS NULL) = (receipt IS NULL))
);
CREATE INDEX import_prerequisites ON import_operations(project_id, lease_generation, plan_digest);
