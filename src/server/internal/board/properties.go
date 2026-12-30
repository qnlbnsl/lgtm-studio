package board

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A passing review also settles the subject. A request for changes must
// remain possible even when that subject no longer has current proof.
func propertySubject(task taskRow, req *linkv1.FinishTaskRequest) string {
	if task.SubjectID != nil && req.GetVerdict() == linkv1.ReviewVerdict_REVIEW_VERDICT_PASS {
		return *task.SubjectID
	}
	return ""
}

// A project may have accepted proof for this path in an earlier sprint.
// A changed hash needs a new caught edit for this exact file. A passing
// mutation on another file in the same run cannot refresh the property.
// Only the explicit deletion marker leaves no logic to mutate. Keep the old
// snapshot so that reintroducing a different file still needs new proof.
func checkPropertyAdmission(ctx context.Context, tx *store.Tx, task taskRow, tested *taskTestEvidence, req *linkv1.FinishTaskRequest) error {
	subject := propertySubject(task, req)
	if tested == nil && subject == "" {
		return nil
	}
	installed, err := testGateInstalled(ctx, tx)
	if err != nil || !installed {
		return err
	}
	var runID string
	if tested != nil {
		runID = tested.RunID
	}
	var number int
	var path string
	err = tx.QueryRow(ctx, `
WITH previous AS (
    SELECT DISTINCT ON (p.statement_number, p.source_path)
           p.statement_number, p.source_path, p.source_sha256
    FROM test_statement_properties p JOIN end_result_statements e
      ON e.project_id = p.project_id AND e.number = p.statement_number
    WHERE p.project_id = $1 AND NOT e.removed AND NOT e.exclusion
    ORDER BY p.statement_number, p.source_path, p.admitted_at DESC, p.run_id DESC
)
SELECT p.statement_number, p.source_path FROM previous p JOIN test_runs r
  ON r.selection->'Logic' ? p.source_path
WHERE (r.id = $2 OR r.id = (SELECT run_id FROM test_task_runs WHERE task_id = $3))
  AND r.class = 'check' AND (r.state='passed' OR r.accepted_failures<>'[]') AND r.test_files <> '{}'
  AND r.logic_hashes->>p.source_path IS DISTINCT FROM 'git-deleted'
  AND r.logic_hashes->>p.source_path IS DISTINCT FROM p.source_sha256
  AND NOT EXISTS (
    SELECT FROM test_property_ledger l WHERE l.parent_id = r.id AND l.source_path = p.source_path
      AND l.proof_state = 'passed' AND l.edit_state = 'caught'
      AND encode(l.source_sha256, 'hex') = r.logic_hashes->>p.source_path)
ORDER BY p.statement_number, p.source_path LIMIT 1`, task.ProjectID, runID, subject).Scan(&number, &path)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED, staleProperty(number, path))
}

func staleProperty(number int, path string) string {
	return fmt.Sprintf("The property for statement %d is stale. Run the indexed tests with mutation proof for %q.", number, path)
}

// Only a done task contributes a property. The sprint is the narrowest
// existing link to approved end-result statements. Also renew an existing
// statement's proof when a later sprint changes its covered file.
func recordTaskProperties(ctx context.Context, tx *store.Tx, task taskRow, tested *taskTestEvidence, req *linkv1.FinishTaskRequest) error {
	subject := propertySubject(task, req)
	if tested == nil && subject == "" {
		return nil
	}
	installed, err := testGateInstalled(ctx, tx)
	if err != nil || !installed {
		return err
	}
	if subject != "" {
		if _, err := tx.Exec(ctx, `UPDATE test_task_runs a SET admitted_at = clock_timestamp()
FROM tasks t WHERE t.id = a.task_id AND t.id = $1 AND t.state = 'done'`, subject); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `
INSERT INTO test_statement_properties
    (project_id, sprint_id, task_id, admitted_at, statement_number, statement_revision, statement_text,
     run_id, tree_id, source_path, source_sha256, test_hashes, definition_sha256, selection,
     mutation_run_id, byte_offset, line_number, original, replacement, caught_by)
SELECT t.project_id, s.id, t.id, a.admitted_at, e.number, e.revision, e.text,
       a.run_id, l.tree_id, l.source_path, encode(l.source_sha256,'hex'),
       coalesce((SELECT jsonb_object_agg(h.key,h.value) FROM jsonb_each(l.test_hashes) h
                 WHERE l.selection->'Tests' ? h.key), '{}'),
       l.definition_sha256, l.selection, l.mutation_run_id,
       l.byte_offset, l.line_number, l.original, l.replacement, l.caught_by
FROM tasks t JOIN test_task_runs a ON a.task_id=t.id
JOIN sprints s ON s.id=t.sprint_id AND s.project_id=t.project_id
JOIN project_stages stage ON stage.project_id=t.project_id AND stage.end_result_agreed
JOIN end_result_statements e ON e.project_id=t.project_id AND e.revision<=stage.agreed_revision
JOIN test_property_ledger l ON l.parent_id=a.run_id AND l.repository_id=s.repository_id
JOIN test_runs r ON r.id=a.run_id AND r.class='check' AND (r.state='passed' OR r.accepted_failures<>'[]')
WHERE t.id=ANY($1) AND t.state='done' AND NOT e.removed AND NOT e.exclusion
  AND l.proof_state='passed' AND l.edit_state='caught'
  AND encode(l.source_sha256,'hex')=r.logic_hashes->>l.source_path
  AND (e.number=ANY(s.statements) OR EXISTS (
      SELECT FROM test_statement_properties prior WHERE prior.project_id=t.project_id
        AND prior.statement_number=e.number AND prior.source_path=l.source_path))
ON CONFLICT DO NOTHING`, []string{task.ID, subject})
	return err
}

// Read only admitted tasks. Unaccepted tests, unrelated paths and other
// projects sharing a repository cannot invalidate a sprint's property.
func propertyHold(ctx context.Context, q querier, sprintID string) (string, error) {
	var number int
	var path string
	err := q.QueryRow(ctx, `
WITH latest AS (
    SELECT DISTINCT ON (p.statement_number, p.source_path)
           p.project_id, p.statement_number, p.source_path, p.source_sha256, p.admitted_at
    FROM sprints s JOIN test_statement_properties p
      ON p.project_id=s.project_id AND (p.statement_number=ANY(s.statements) OR p.sprint_id=s.id)
    JOIN end_result_statements e ON e.project_id=p.project_id AND e.number=p.statement_number
    WHERE s.id=$1 AND NOT e.removed AND NOT e.exclusion
    ORDER BY p.statement_number,p.source_path,p.admitted_at DESC,p.run_id DESC
)
SELECT p.statement_number,p.source_path
FROM latest p CROSS JOIN LATERAL (
    SELECT r.logic_hashes->>p.source_path AS hash
    FROM tasks t JOIN test_task_runs a ON a.task_id=t.id
    JOIN test_runs r ON r.id=a.run_id
    WHERE t.project_id=p.project_id AND t.state='done' AND a.admitted_at>p.admitted_at
      AND r.class='check' AND (r.state='passed' OR r.accepted_failures<>'[]') AND r.test_files <> '{}'
      AND r.selection->'Logic' ? p.source_path
    ORDER BY a.admitted_at DESC, a.run_id DESC LIMIT 1
) next
WHERE next.hash IS DISTINCT FROM 'git-deleted' AND next.hash IS DISTINCT FROM p.source_sha256
ORDER BY p.statement_number,p.source_path LIMIT 1`, sprintID).Scan(&number, &path)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return staleProperty(number, path), nil
}
