package board

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// maxWordingBytes limits the statements in one brief. The worker reads the rest with read_task.
const maxWordingBytes = 8192

// lockWording keeps the statements of a project as they are until the write ends, so that the
// recorded wording is the one that the worker receives. Every change of a statement writes this row.
func lockWording(ctx context.Context, tx *store.Tx, projectID string) error {
	_, err := tx.Exec(ctx, "SELECT 1 FROM project_stages WHERE project_id = $1 FOR SHARE", projectID)
	return err
}

// taskWording returns the statements that a worker receives with a task: those of its sprint and
// the exclusions of the project. A reviewer receives the whole scope of the project. next is the
// last number of a page that does not hold them all.
func taskWording(ctx context.Context, q querier, task taskRow) (text string, next *uint32, err error) {
	if task.Kind == linkv1.TaskKind_TASK_KIND_REVIEW {
		page, err := scopePage(ctx, q, task.ProjectID, 0)
		if err != nil {
			return "", nil, err
		}
		return page.GetScope(), page.NextScopeAfter, nil
	}
	rows, err := q.Query(ctx, `
SELECT e.number, e.text, e.exclusion
FROM sprints s JOIN end_result_statements e ON e.project_id = s.project_id
WHERE s.id = $1 AND NOT e.removed AND NOT e.dropped_by_owner AND (e.exclusion OR e.number = ANY(s.statements))
ORDER BY e.number`, task.SprintID)
	if err != nil {
		return "", nil, err
	}
	type statement struct {
		Number    uint32
		Text      string
		Exclusion bool
	}
	statements, err := pgx.CollectRows(rows, pgx.RowToStructByPos[statement])
	if err != nil {
		return "", nil, err
	}
	var b strings.Builder
	for i, s := range statements {
		label := "requested"
		if s.Exclusion {
			label = "excluded"
		}
		line := fmt.Sprintf("E%d (%s) %q\n", s.Number, label, s.Text)
		if i > 0 && b.Len()+len(line) > maxWordingBytes {
			return b.String(), &statements[i-1].Number, nil
		}
		b.WriteString(line)
	}
	return b.String(), nil, nil
}

// recordWording keeps the wording that a worker receives with its task, up to the last statement
// that it was given. Another hand-over replaces it. A review that asks for changes does not,
// because the author repairs the same assignment.
func recordWording(ctx context.Context, tx *store.Tx, taskID string, through *uint32) error {
	if _, err := tx.Exec(ctx, "DELETE FROM task_wordings WHERE task_id = $1", taskID); err != nil {
		return err
	}
	last := int64(math.MaxInt32)
	if through != nil {
		last = int64(*through)
	}
	return addWording(ctx, tx, taskID, 0, last)
}

// addWording records the statements after one number and up to another. It keeps what the worker
// already received: a statement that changed since then is new work.
func addWording(ctx context.Context, tx *store.Tx, taskID string, after, last int64) error {
	_, err := tx.Exec(ctx, `
INSERT INTO task_wordings (task_id, number, revision, exclusion)
SELECT t.id, e.number, e.revision, e.exclusion
FROM tasks t JOIN sprints s ON s.id = t.sprint_id JOIN end_result_statements e ON e.project_id = s.project_id
WHERE t.id = $1 AND NOT e.removed AND NOT e.dropped_by_owner AND (e.exclusion OR e.number = ANY(s.statements))
    AND e.number > $2::bigint AND e.number <= $3::bigint
ON CONFLICT (task_id, number) DO NOTHING`, taskID, after, last)
	return err
}

// unansweredStatements lists the statements of a sprint that no finished work answers in their
// current wording and under the current exclusions. The evidence for a statement is one of:
//   - a passing product review whose reviewer was given that wording,
//   - a finished task that names the statement and was handed out with that wording,
//   - when no task names it, every finished task that names no statement.
//
// The last rule needs all of them, because nothing says which of them did the work. A move, the
// owner's override and a review that ended without a verdict are not evidence.
func unansweredStatements(ctx context.Context, q querier, sprintID string) ([]int, error) {
	rows, err := q.Query(ctx, `
WITH active AS (
    SELECT e.number, e.revision, e.exclusion
    FROM sprints s JOIN end_result_statements e ON e.project_id = s.project_id
    WHERE s.id = $1 AND NOT e.removed AND NOT e.dropped_by_owner AND (e.exclusion OR e.number = ANY(s.statements))
), finished AS (
    SELECT t.id, t.kind, NOT EXISTS (SELECT 1 FROM task_statements n WHERE n.task_id = t.id) AS unnamed,
        NOT EXISTS (SELECT 1 FROM active x WHERE x.exclusion AND NOT EXISTS (
            SELECT 1 FROM task_wordings w WHERE w.task_id = t.id AND w.number = x.number
                AND w.revision = x.revision AND w.exclusion)) AS bounded
    FROM tasks t WHERE t.sprint_id = $1 AND t.state = 'done' AND (t.kind <> 3 OR EXISTS (
        SELECT 1 FROM review_series r WHERE r.id = t.series_id AND r.kind = 2 AND r.state = 2 AND t.verdict = 1
            AND t.round = (SELECT max(l.number) FROM review_rounds l WHERE l.series_id = r.id)))
), answers AS (
    SELECT a.number, f.id, f.kind, f.unnamed,
        EXISTS (SELECT 1 FROM task_statements n WHERE n.task_id = f.id AND n.number = a.number) AS named,
        f.bounded AND EXISTS (SELECT 1 FROM task_wordings w WHERE w.task_id = f.id AND w.number = a.number
            AND w.revision = a.revision AND NOT w.exclusion) AS current
    FROM active a CROSS JOIN finished f WHERE NOT a.exclusion
)
SELECT a.number FROM active a WHERE NOT a.exclusion
    AND NOT EXISTS (SELECT 1 FROM answers x WHERE x.number = a.number AND x.current AND (x.kind = 3 OR x.named))
    AND (EXISTS (SELECT 1 FROM answers x WHERE x.number = a.number AND x.kind <> 3 AND x.named)
        OR NOT EXISTS (SELECT 1 FROM answers x WHERE x.number = a.number AND x.kind <> 3 AND x.unnamed)
        OR EXISTS (SELECT 1 FROM answers x WHERE x.number = a.number AND x.kind <> 3 AND x.unnamed AND NOT x.current))
ORDER BY a.number`, sprintID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int])
}

// wordingHold is the sentence that stops a sprint whose work answers an earlier wording.
func wordingHold(ctx context.Context, q querier, sprintID string) (string, error) {
	numbers, err := unansweredStatements(ctx, q, sprintID)
	if err != nil || len(numbers) == 0 {
		return "", err
	}
	return fmt.Sprintf("Statement E%d has no finished work under its current wording and exclusions. "+
		"Finish a task that names it in statements, or pass a product review.", numbers[0]), nil
}
