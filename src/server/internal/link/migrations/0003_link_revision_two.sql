ALTER TABLE link_machines
    ADD COLUMN admitted_run_id text,
    ADD COLUMN ready_run_id text;

CREATE TABLE link_runs (
    machine_id text NOT NULL REFERENCES link_machines (machine_id) ON DELETE CASCADE,
    run_id text NOT NULL,
    replay_through bigint NOT NULL CHECK (replay_through >= 0),
    PRIMARY KEY (machine_id, run_id)
);

ALTER TABLE link_commands
    DROP CONSTRAINT link_commands_action,
    DROP CONSTRAINT link_commands_outcome,
    DROP CONSTRAINT link_commands_result_dispatched,
    ADD CONSTRAINT link_commands_action CHECK (action IN ('scan_harnesses', 'set_state', 'restart', 'look_at_folder')),
    ADD COLUMN handoff_started boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT link_commands_outcome CHECK (
        outcome IN ('done', 'failed', 'expired', 'unsupported', 'interrupted', 'timed_out', 'removed', 'history_restored')
    ),
    ADD CONSTRAINT link_commands_result_dispatched CHECK (
        CASE WHEN outcome = 'history_restored' THEN handoff_started AND action <> 'set_state'
            ELSE dispatched OR outcome IS NULL OR outcome IN ('timed_out', 'removed')
        END
    ),
    ADD COLUMN staged_outcome text,
    ADD COLUMN staged_event_number bigint,
    ADD CONSTRAINT link_commands_stage CHECK (
        (staged_outcome IS NULL AND staged_event_number IS NULL)
        OR (
            staged_outcome IS NOT NULL AND staged_event_number IS NOT NULL
            AND staged_event_number > 0
            AND staged_outcome IN ('done', 'failed', 'expired', 'unsupported', 'interrupted')
            AND (action <> 'set_state' OR staged_outcome <> 'expired')
            AND dispatched AND sent_stream_id IS NOT NULL AND sent_stream_id <> ''
            AND outcome IS NULL AND finished_at IS NULL AND payload IS NOT NULL
        )
    );

DROP INDEX link_commands_pending;
CREATE INDEX link_commands_pending
    ON link_commands (machine_id, seq) WHERE outcome IS NULL AND staged_outcome IS NULL;

DROP INDEX link_commands_expirable;
CREATE INDEX link_commands_expirable
    ON link_commands (expires_at, machine_id, seq)
    WHERE outcome IS NULL AND staged_outcome IS NULL AND action <> 'set_state';

CREATE INDEX link_commands_staged
    ON link_commands (machine_id, staged_event_number, seq) WHERE staged_event_number IS NOT NULL;

ALTER TABLE link_commands
    ADD COLUMN failed_request_until timestamptz,
    ADD CONSTRAINT link_commands_failed_request CHECK (
        failed_request_until IS NULL
        OR (outcome IS NOT NULL AND outcome = 'history_restored'
            AND action IN ('scan_harnesses', 'restart')
            AND finished_at IS NOT NULL AND finished_at < failed_request_until)
    );

CREATE INDEX link_commands_failed_request_due
    ON link_commands (failed_request_until, machine_id, seq) WHERE failed_request_until IS NOT NULL;
