-- Stage 2, part 9, sprint C: the records of the terminals that the owner opens on machines. No
-- byte of a terminal is stored: a record holds only its name, its place, its machine and its
-- state.
--
-- The place is a project, a repository or a machine. A project's or a repository's terminal names
-- the checkout in which its shell started: an agent's worktree or a repository folder.
--
-- The state is one of these:
--   starting  the server asked the machine to open the shell and has no answer yet;
--   open      the shell runs;
--   closing   the owner, the idle limit or the switch closed it while its machine was offline,
--             and the server closes the shell when the machine connects;
--   ended     the shell exited or was closed.
-- An ended terminal leaves the list 10 minutes after its end, and its row is deleted then.
CREATE TABLE terminals (
    id text PRIMARY KEY,
    name text NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 64),
    place_kind text NOT NULL CHECK (place_kind IN ('project', 'repository', 'machine')),
    place_id text NOT NULL,
    checkout_kind text CHECK (checkout_kind IN ('agent', 'folder')),
    checkout_id text,
    machine_id text NOT NULL,
    folder_label text NOT NULL,
    state text NOT NULL CHECK (state IN ('starting', 'open', 'closing', 'ended')),
    opened_at timestamptz NOT NULL,
    ended_at timestamptz,
    exit_code integer,
    CHECK ((checkout_kind IS NULL) = (checkout_id IS NULL)),
    CHECK ((state = 'ended') = (ended_at IS NOT NULL))
);

CREATE INDEX terminals_machine ON terminals (machine_id) WHERE state <> 'ended';
CREATE INDEX terminals_ended ON terminals (ended_at) WHERE state = 'ended';
