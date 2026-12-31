-- Only the built-in import uses machine resource budgets. Custom workflows
-- retain their explicit constraints.
UPDATE workflow_run_limits SET amount=8192
WHERE resource='agent' AND place IN ('','builder','reviewer','test-writer')
 AND run_id IN (SELECT id FROM workflow_runs WHERE workflow_scope='shipped' AND workflow_id='repository-import');
