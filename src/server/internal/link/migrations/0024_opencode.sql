ALTER TABLE harness_installs DROP CONSTRAINT harness_installs_harness_check;
ALTER TABLE harness_installs ADD CONSTRAINT harness_installs_harness_check
    CHECK (harness IN ('claude', 'codex', 'antigravity', 'cursor', 'opencode'));
