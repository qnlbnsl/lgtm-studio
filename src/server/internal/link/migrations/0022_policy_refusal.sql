ALTER TABLE link_commands ADD COLUMN policy_refused boolean NOT NULL DEFAULT false;
ALTER TABLE link_commands DROP CONSTRAINT link_commands_result_dispatched;
ALTER TABLE link_commands ADD CONSTRAINT link_commands_result_dispatched CHECK (
 CASE WHEN outcome='history_restored' THEN handoff_started AND action<>'set_state'
 ELSE dispatched OR outcome IS NULL OR outcome IN ('timed_out','removed')
      OR (outcome='failed' AND policy_refused)
 END
);
