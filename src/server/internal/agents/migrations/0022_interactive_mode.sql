ALTER TABLE agents
    ADD COLUMN run_mode integer NOT NULL DEFAULT 1 CHECK (run_mode IN (1, 2)),
    ADD COLUMN control integer NOT NULL DEFAULT 1 CHECK (control BETWEEN 1 AND 6),
    ADD COLUMN control_revision bigint NOT NULL DEFAULT 0 CHECK (control_revision >= 0),
    ADD COLUMN start_mode integer NOT NULL DEFAULT 1 CHECK (start_mode IN (1, 2)),
    ADD COLUMN writer_fence bigint NOT NULL DEFAULT 0 CHECK (writer_fence >= 0),
    ADD COLUMN writer_closed boolean NOT NULL DEFAULT false,
    ADD COLUMN terminal_id text,
    ADD COLUMN terminal_state integer NOT NULL DEFAULT 0 CHECK (terminal_state BETWEEN 0 AND 5),
    ADD COLUMN terminal_run_id text,
    ADD COLUMN handoff_mode integer CHECK (handoff_mode IN (1, 2)),
    ADD COLUMN handoff_stop_id text,
    ADD COLUMN handoff_closing boolean NOT NULL DEFAULT false,
    ADD COLUMN handoff_replacement boolean NOT NULL DEFAULT false;

ALTER TABLE agent_waiting_messages ADD COLUMN held_for_control boolean NOT NULL DEFAULT false;
