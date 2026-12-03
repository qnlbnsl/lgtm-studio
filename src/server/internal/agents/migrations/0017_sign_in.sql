-- Stage 2, part 6. The sign-in of each start.

-- The sign-in that the agent's latest start received, and the revision of its secret at that time.
-- A harness without sign-ins of the server, and an agent whose start received none, has neither.
-- sign_in_renewal marks a living agent whose sign-in's secret changed after its start: "waiting"
-- until its current turn ends, then "stopping" until its start ends and the server starts it again
-- on its saved conversation with the new secret (rule 21). The sign-in has no foreign key, because
-- the Sign-ins part keeps its records in its own tables, and a removed sign-in leaves the agent's
-- record as it was; a resume then takes the preferred sign-in.
ALTER TABLE agents
    ADD COLUMN sign_in_id text,
    ADD COLUMN sign_in_revision bigint,
    ADD COLUMN sign_in_renewal text;
ALTER TABLE agents ADD CONSTRAINT agents_sign_in CHECK (
    (sign_in_id IS NULL) = (sign_in_revision IS NULL)
    AND (sign_in_id IS NULL OR sign_in_id ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')
    AND (sign_in_revision IS NULL OR sign_in_revision >= 0)
    AND (sign_in_renewal IS NULL OR (sign_in_id IS NOT NULL AND sign_in_renewal IN ('waiting', 'stopping')))
);
CREATE INDEX agents_sign_in ON agents (sign_in_id) WHERE sign_in_id IS NOT NULL;

-- The sign-in with which the newest description of a machine's harness runs. Absent for a
-- description without one.
ALTER TABLE harness_choices ADD COLUMN sign_in_id text;

-- The account that each machine reported for a sign-in, by the opaque identifier of that machine.
-- The client derives the identifier with a key of its own, so one account of one sign-in has
-- another identifier on each machine. The Usage part keys the account row of a sign-in by the
-- sign-in, and compares a machine's reading with the identifier that the same machine reported.
CREATE TABLE usage_sign_in_accounts (
    sign_in_id text NOT NULL,
    machine_id text NOT NULL,
    account_id text NOT NULL CHECK (account_id ~ '^[0-9a-f]{64}$'),
    PRIMARY KEY (sign_in_id, machine_id)
);
CREATE INDEX usage_sign_in_accounts_machine ON usage_sign_in_accounts (machine_id);
