package board

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// A sprint can spend time in verification or review after its tasks passed.
// Check the held evidence again on forward moves. A return to build stays
// available for repairs, even if a definition changed during review.
func evidenceMove(w *webv1.Workflow, from, to string) bool {
	start, end := workflow.Phase(w, from).GetLane(), workflow.Phase(w, to).GetLane()
	if end >= webv1.SprintLane_SPRINT_LANE_REVIEW && end > start {
		return true
	}
	for _, move := range workflow.Moves(w, from, to) {
		switch move.GetGate() {
		case workflow.GateTasksDone, workflow.GateReviewClosed, workflow.GateFixUsersCannotSee:
			return true
		}
	}
	return false
}

// evidenceHold is one rule for the board's preview and for the moves of the lead and the owner. An
// override passes a scheduling gate and never this. A sprint enters its review without an answer to
// its current wording, because the product review can be that answer.
func evidenceHold(ctx context.Context, q querier, w *webv1.Workflow, sprintID, from, to string) (string, error) {
	if finalMove(w, from, to) && workflow.Phase(w, "import") == nil {
		if reason, err := wordingHold(ctx, q, sprintID); err != nil || reason != "" {
			return reason, err
		}
	}
	if !evidenceMove(w, from, to) {
		return "", nil
	}
	return testEvidence(ctx, q, w, sprintID)
}

func testEvidence(ctx context.Context, q querier, w *webv1.Workflow, sprintID string) (string, error) {
	if !w.GetSettings().GetTests() {
		return "", nil
	}
	installed, err := testGateInstalled(ctx, q)
	if err != nil || !installed {
		return "", err
	}
	// Finished tasks keep the admitted run. If its definition is stale, a
	// repeat on that exact tree under the new definition can restore proof.
	rows, err := q.Query(ctx, `
SELECT t.id, t.project_id, t.number, t.kind, t.files, t.files_changed, coalesce(r.tree_id,''),coalesce(a.base_commit,'')
FROM tasks t JOIN projects p ON p.id=t.project_id
LEFT JOIN test_task_runs a ON a.task_id=t.id
LEFT JOIN test_runs r ON r.id=a.run_id AND r.repository_id=p.repository_id
LEFT JOIN test_definitions d ON d.repository_id=p.repository_id
LEFT JOIN test_repository_presets preset ON preset.repository_id=p.repository_id
WHERE t.sprint_id=$1 AND t.state='done'
  AND (a.task_id IS NOT NULL OR (NOT t.legacy_test_exempt AND
       (t.commit IS NOT NULL OR cardinality(t.files_changed)>0 OR t.kind IN ($2,$3))))
  AND (r.id IS NULL OR r.definition_sha256 IS DISTINCT FROM coalesce(d.sha256,preset.sha256)
       OR r.mutation_state NOT IN ('unavailable','passed') OR r.class='mutation')
ORDER BY t.number`, sprintID, int32(linkv1.TaskKind_TASK_KIND_BUILD), int32(linkv1.TaskKind_TASK_KIND_TESTS))
	if err != nil {
		return "", err
	}
	type stale struct {
		ID, Project    string
		Number, Kind   int32
		Files, Changed []string
		Tree, Base     string
	}
	tasks, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stale])
	if err != nil {
		return "", err
	}
	for _, t := range tasks {
		task := taskRow{ID: t.ID, ProjectID: t.Project, Kind: linkv1.TaskKind(t.Kind), Files: t.Files}
		testsFirst := task.Kind == linkv1.TaskKind_TASK_KIND_TESTS && w.GetSettings().GetTestsFirst()
		var evidence *taskTestEvidence
		if t.Tree != "" {
			evidence, err = matchingTaskRun(ctx, q, task, &linkv1.FinishTaskRequest{TreeId: &t.Tree, BaseCommit: t.Base, FilesChanged: t.Changed}, testsFirst)
			if err != nil {
				return "", err
			}
		}
		if evidence == nil {
			return fmt.Sprintf("Task %d needs a run of its tree under the current approved test definition.", t.Number), nil
		}
	}
	return propertyHold(ctx, q, sprintID)
}
