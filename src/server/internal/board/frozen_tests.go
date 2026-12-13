package board

import (
	"context"
	"slices"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Compare only the task's accepted tests and those of its tests-first partner.
// An unrelated task in the same project can use another branch.
func changedFrozenTests(ctx context.Context, tx *store.Tx, task taskRow, runID string) ([]string, error) {
	ids := []string{task.ID}
	if task.TestsTaskID != nil {
		ids = append(ids, *task.TestsTaskID)
	}
	rows, err := tx.Query(ctx, `
SELECT DISTINCT f.key FROM test_task_runs t
CROSS JOIN LATERAL jsonb_each_text(t.frozen_tests) f
JOIN test_runs r ON r.id=$2
WHERE t.task_id=ANY($1) AND (r.test_hashes->>f.key) IS DISTINCT FROM f.value
ORDER BY f.key`, ids, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var changed []string
	for rows.Next() {
		var file string
		if err := rows.Scan(&file); err != nil {
			return nil, err
		}
		changed = append(changed, file)
	}
	return changed, rows.Err()
}

// A passing review accepts the checks in the subject's run and any tests
// written and run during the review. Keep the original content hashes until
// another independent review explicitly accepts replacements.
func freezeAcceptedTests(ctx context.Context, tx *store.Tx, subjectID, reviewID string) error {
	installed, err := testGateInstalled(ctx, tx)
	if err != nil || !installed {
		return err
	}
	rows, err := tx.Query(ctx, `
SELECT t.task_id, r.test_hashes, coalesce(r.selection->'Tests','[]')
FROM test_task_runs t JOIN test_runs r ON r.id=t.run_id
WHERE t.task_id=ANY($1) ORDER BY t.task_id=$2`, []string{subjectID, reviewID}, reviewID)
	if err != nil {
		return err
	}
	defer rows.Close()
	frozen := map[string]string{}
	for rows.Next() {
		var taskID string
		var hashes map[string]string
		var names []string
		if err := rows.Scan(&taskID, &hashes, &names); err != nil {
			return err
		}
		for name, hash := range hashes {
			if slices.Contains(names, name) {
				frozen[name] = hash
			}
		}
	}
	if err := rows.Err(); err != nil || len(frozen) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE test_task_runs SET frozen_tests = frozen_tests || $2::jsonb WHERE task_id=$1`, subjectID, frozen)
	return err
}

// Recheck the held definition when a reviewer passes the work. A request for
// changes is always allowed, including when a definition was replaced.
func checkReviewEvidence(ctx context.Context, tx *store.Tx, task taskRow, workerID string, req *linkv1.FinishTaskRequest) error {
	if task.SubjectID == nil || req.GetVerdict() != linkv1.ReviewVerdict_REVIEW_VERDICT_PASS {
		return nil
	}
	if err := checkTaker(ctx, tx, task, workerID); err != nil {
		return err
	}
	installed, err := testGateInstalled(ctx, tx)
	if err != nil || !installed {
		return err
	}
	var stale bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (
SELECT FROM test_task_runs t LEFT JOIN test_runs r ON r.id=t.run_id
LEFT JOIN test_definitions d ON d.repository_id=r.repository_id
LEFT JOIN test_repository_presets p ON p.repository_id=r.repository_id
WHERE t.task_id=$1 AND (r.id IS NULL OR r.definition_sha256 IS DISTINCT FROM coalesce(d.sha256,p.sha256)))`, *task.SubjectID).Scan(&stale)
	if err != nil {
		return err
	}
	if stale {
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED, "The approved test definition changed. Request changes so the builder can submit current evidence.")
	}
	return nil
}
