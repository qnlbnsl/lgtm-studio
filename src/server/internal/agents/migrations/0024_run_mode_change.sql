-- The interactive parity design of 2026-12-04, rules 1 and 2: the run mode is the type of an agent
-- and nobody holds its conversation. The record of a holder goes, and an agent carries the state
-- of a change of its run mode instead: 1 none, 2 changing, 3 failed, as RunModeChangeState numbers
-- them. The handoff columns of 0022 keep the inner steps of a change: handoff_mode is the mode of
-- the start that the change opens, handoff_stop_id the stop or close that it sent, handoff_closing
-- that the earlier writer closes, and handoff_replacement that the current start is the change's.
ALTER TABLE agents
    DROP COLUMN control,
    DROP COLUMN control_revision,
    ADD COLUMN run_mode_change integer NOT NULL DEFAULT 1 CHECK (run_mode_change BETWEEN 1 AND 3),
    ADD COLUMN run_mode_change_cause text CHECK (octet_length(run_mode_change_cause) BETWEEN 1 AND 1024),
    ADD CONSTRAINT agents_run_mode_change_cause CHECK ((run_mode_change = 3) = (run_mode_change_cause IS NOT NULL));

-- Nothing waits for a holder any more. A message that waits during a change is an ordinary
-- waiting message.
ALTER TABLE agent_waiting_messages DROP COLUMN held_for_control;
