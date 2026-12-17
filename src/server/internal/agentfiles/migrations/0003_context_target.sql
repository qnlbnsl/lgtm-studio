-- The target supplied to the current start. A later edit applies to future starts.
ALTER TABLE agent_start_setups ADD COLUMN context_target bytea;
