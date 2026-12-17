-- Every decision concerns one immutable proposal. A changed file replaces
-- the wait, so an old decision cannot wake a newer import attempt.
CREATE TABLE test_import_waits (
    project_id text PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    proposal_id text NOT NULL REFERENCES test_proposals(id) ON DELETE CASCADE
);
CREATE INDEX test_import_waits_proposal ON test_import_waits(proposal_id);

-- Recover imports that were already blocked on the original run's proposal.
-- Never guess between proposals or infer approval from a conversation.
INSERT INTO test_import_waits (project_id, proposal_id)
SELECT p.id, t.id FROM projects p
JOIN test_runs r ON r.project_id=p.id AND r.repository_id=p.repository_id
JOIN test_proposals t ON t.run_id=r.id AND t.repository_id=p.repository_id
WHERE p.import_request_id IS NOT NULL AND NOT p.deleted AND NOT p.archived
  AND t.decision IS NULL AND r.definition_differs AND r.class='check'
  AND NOT EXISTS (SELECT 1 FROM test_proposals other WHERE other.repository_id=p.repository_id
                  AND other.decision IS NULL AND other.id<>t.id)
  AND NOT EXISTS (SELECT 1 FROM test_runs newer WHERE newer.project_id=p.id
                  AND newer.created_at>r.created_at AND NOT newer.definition_differs);

-- Keep the source of the definition at run time even after later approvals.
ALTER TABLE test_runs ADD COLUMN used_preset boolean;
UPDATE test_runs SET used_preset=true
WHERE definition_differs AND NOT EXISTS (
  SELECT 1 FROM test_definitions d WHERE d.repository_id=test_runs.repository_id
) AND EXISTS (
  SELECT 1 FROM test_repository_presets pr WHERE pr.repository_id=test_runs.repository_id
  AND pr.sha256=test_runs.definition_sha256
);
