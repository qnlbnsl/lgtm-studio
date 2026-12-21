-- Keep the source of the definition at run time even after later approvals.
ALTER TABLE test_runs ADD COLUMN used_preset boolean;
UPDATE test_runs SET used_preset=true
WHERE definition_differs AND NOT EXISTS (
  SELECT 1 FROM test_definitions d WHERE d.repository_id=test_runs.repository_id
) AND EXISTS (
  SELECT 1 FROM test_repository_presets pr WHERE pr.repository_id=test_runs.repository_id
  AND pr.sha256=test_runs.definition_sha256
);
