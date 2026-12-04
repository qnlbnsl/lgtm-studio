CREATE TABLE git_remote_operations (
    id text PRIMARY KEY,
    machine_id text NOT NULL,
    folder_id text NOT NULL,
    project_id text NOT NULL,
    checkout_path text NOT NULL,
    accepted_head text NOT NULL,
    operation smallint NOT NULL CHECK (operation IN (1, 2, 3)),
    state smallint NOT NULL CHECK (state BETWEEN 1 AND 12),
    head text,
    failure text NOT NULL DEFAULT '' CHECK (octet_length(failure) <= 512),
    dispatched boolean NOT NULL DEFAULT false,
    command_id text UNIQUE
);

-- Terminal receipts do not take a lock on the checkout.
CREATE UNIQUE INDEX git_remote_active_checkout ON git_remote_operations (machine_id, md5(checkout_path))
WHERE state IN (9, 12);
