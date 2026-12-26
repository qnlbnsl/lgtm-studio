package board

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// StartableTask checks the dependencies, checkout and review subject of queued task x.
const StartableTask = `NOT EXISTS(SELECT 1 FROM tasks d WHERE d.id=ANY(x.depends_on) AND d.state<>'done')
 AND NOT EXISTS(SELECT 1 FROM tasks c WHERE c.sprint_id=x.sprint_id AND c.state='claimed' AND c.files && x.files)
 AND (x.subject_task_id IS NULL OR EXISTS(SELECT 1 FROM tasks s WHERE s.id=x.subject_task_id AND s.state='review'))`

// The last completed dependency can be the subject that just passed its
// review. Releasing a claimed file can also make a queued task runnable.
// Do not ask a lead to inspect work still blocked on a different sibling.
func nextTaskAction(ctx context.Context, q querier, t taskRow) (bool, error) {
	var ready bool
	err := q.QueryRow(ctx, `SELECT
 NOT EXISTS(SELECT 1 FROM tasks WHERE sprint_id=$1 AND state NOT IN ('done','dropped'))
 OR EXISTS(SELECT 1 FROM tasks x WHERE x.sprint_id=$1 AND x.state='queued'
 AND ($2=ANY(x.depends_on) OR $3=ANY(x.depends_on) OR x.files && $4)
 AND `+StartableTask+`)
 OR ($5 AND NOT EXISTS(SELECT 1 FROM tasks r WHERE r.sprint_id=$1 AND r.kind=$6
 AND r.subject_task_id IS NULL AND r.state NOT IN ('done','dropped')))`, t.SprintID, t.ID, deref(t.SubjectID), nonNil(t.Files), t.Kind == linkv1.TaskKind_TASK_KIND_REVIEW && t.SubjectID == nil, int32(linkv1.TaskKind_TASK_KIND_REVIEW)).Scan(&ready)
	return ready, err
}

// Use the saved transition number. A delayed assignment or blocker may
// become stale even if the task returns to the same state on a retry.
func taskEventKey(ctx context.Context, q querier, task string) (string, error) {
	var revision int
	var phase string
	// A readiness post cannot later turn into the sprint's final handoff.
	var complete bool
	err := q.QueryRow(ctx, `SELECT t.last_event_number,s.phase_id,
    t.state='done' AND NOT EXISTS(SELECT 1 FROM tasks x WHERE x.sprint_id=t.sprint_id AND x.state NOT IN ('done','dropped'))
    FROM tasks t JOIN sprints s ON s.id=t.sprint_id WHERE t.id=$1`, task).Scan(&revision, &phase, &complete)
	return fmt.Sprintf("task/%s/%d/%s/%t", task, revision, phase, complete), err
}

func pendingTaskDelivery(ctx context.Context, q querier, p postRow) (bool, error) {
	key, err := taskEventKey(ctx, q, deref(p.TaskID))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil || key != deref(p.EventKey) {
		return false, err
	}
	t, found, err := readTask(ctx, q, p.ProjectID, deref(p.TaskID))
	if err != nil || !found {
		return false, err
	}
	switch t.State {
	case stateClaimed:
		return p.addressedTo(deref(t.Holder)), nil
	case stateReview:
		var unassigned bool
		err = q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM tasks WHERE subject_task_id=$1 AND state='queued')", t.ID).Scan(&unassigned)
		return unassigned, err
	case stateDone:
		return nextTaskAction(ctx, q, t)
	case stateQueued, stateBlocked:
		return true, nil
	}
	return false, nil
}
