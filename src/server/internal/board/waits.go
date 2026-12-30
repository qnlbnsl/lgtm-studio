package board

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A wait on purpose says that a task or a sprint stands still until other work of the project is done.
// Studio wakes nobody for such work while the awaited work can still move.

// OpenWait is the SQL condition that the awaited work of a row of work_waits, by the name ww, is unfinished.
const OpenWait = `EXISTS (SELECT 1 FROM sprints ws WHERE ws.id = ww.for_sprint_id AND ws.phase_id <> 'done')
 AND (ww.for_task_id = '' OR EXISTS (SELECT 1 FROM tasks wt WHERE wt.id = ww.for_task_id AND wt.state NOT IN ('done', 'dropped')))`

const waitReasonLimit = 1024

// WorkPlace is a sprint, or one task of it.
type WorkPlace struct{ Sprint, Task string }

// WaitForWork records or ends a wait of the caller's work.
func (b *Board) WaitForWork(ctx context.Context, tx *store.Tx, agentID string, req *linkv1.WaitForWorkRequest) (*linkv1.WaitForWorkResult, error) {
	_, p, err := b.callerLead(ctx, tx, agentID)
	if err != nil {
		return nil, err
	}
	// The lock of the project keeps two waits from closing a circle.
	if _, err := tx.Exec(ctx, "SELECT id FROM projects WHERE id = $1 FOR UPDATE", p.ID); err != nil {
		return nil, err
	}
	work, _, err := waitPlace(ctx, tx, p.ID, req.TaskId, req.SprintId, "task_id and sprint_id")
	if err != nil {
		return nil, err
	}
	if err := CheckTeamSprint(ctx, tx, agentID, work.Sprint); err != nil {
		return nil, err
	}
	if req.End {
		if _, err := tx.Exec(ctx, "DELETE FROM work_waits WHERE sprint_id = $1 AND task_id = $2", work.Sprint, work.Task); err != nil {
			return nil, err
		}
		return &linkv1.WaitForWorkResult{}, projectsChanged(tx, p.ID)
	}
	if req.Reason == "" || len(req.Reason) > waitReasonLimit {
		return nil, invalid("The reason must have 1 to 1,024 bytes.")
	}
	awaited, done, err := waitPlace(ctx, tx, p.ID, req.ForTaskId, req.ForSprintId, "for_task_id and for_sprint_id")
	if err != nil {
		return nil, err
	}
	if done {
		return nil, invalid("The awaited work is done.")
	}
	if circle, err := WaitsFor(ctx, tx, awaited, work); err != nil {
		return nil, err
	} else if circle {
		return nil, invalid("The awaited work waits for this work.")
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO work_waits (project_id, sprint_id, task_id, reason, for_sprint_id, for_task_id, by_agent_id, since)
VALUES ($1, $2, $3, $4, $5, $6, $7, transaction_timestamp())
ON CONFLICT (sprint_id, task_id) DO UPDATE SET reason = excluded.reason, for_sprint_id = excluded.for_sprint_id,
    for_task_id = excluded.for_task_id, by_agent_id = excluded.by_agent_id, since = excluded.since`,
		p.ID, work.Sprint, work.Task, req.Reason, awaited.Sprint, awaited.Task, agentID); err != nil {
		return nil, err
	}
	return &linkv1.WaitForWorkResult{}, projectsChanged(tx, p.ID)
}

// projectsChanged publishes a project, which shows its waits.
func projectsChanged(tx *store.Tx, projectID string) error {
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: projectID, Change: store.Saved})
}

// waitPlace finds the task or the sprint that a request names, and whether it is done.
func waitPlace(ctx context.Context, tx *store.Tx, projectID string, task, sprint *string, fields string) (place WorkPlace, done bool, err error) {
	if (task == nil) == (sprint == nil) {
		return place, false, invalid("Exactly one of " + fields + " is needed.")
	}
	if task != nil {
		place.Task = *task
		err = tx.QueryRow(ctx, "SELECT sprint_id, state IN ('done', 'dropped') FROM tasks WHERE id = $1 AND project_id = $2", place.Task, projectID).Scan(&place.Sprint, &done)
	} else {
		err = tx.QueryRow(ctx, "SELECT id, phase_id = 'done' FROM sprints WHERE id = $1 AND project_id = $2", *sprint, projectID).Scan(&place.Sprint, &done)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return place, false, invalid("The project has no such task or sprint.")
	}
	return place, done, err
}

// WaitsFor reports whether the end of one piece of work needs another one first, through waits on purpose
// and the dependencies of sprints and tasks.
func WaitsFor(ctx context.Context, tx *store.Tx, from, target WorkPlace) (bool, error) {
	seen, next := map[WorkPlace]bool{}, []WorkPlace{from}
	for len(next) > 0 {
		at := next[0]
		next = next[1:]
		if at.Sprint == target.Sprint && (at.Task == "" || target.Task == "" || at.Task == target.Task) {
			return true, nil
		}
		if seen[at] {
			continue
		}
		seen[at] = true
		// A review also needs the submission of its subject.
		rows, err := tx.Query(ctx, `SELECT ww.for_sprint_id, ww.for_task_id FROM work_waits ww
WHERE ww.sprint_id = $1 AND ($2 = '' OR ww.task_id IN ('', $2)) AND `+OpenWait+`
UNION
SELECT d.id, '' FROM sprints s JOIN sprints d ON d.id = ANY(s.depends_on) WHERE s.id = $1 AND d.phase_id <> 'done'
UNION
SELECT d.sprint_id, d.id FROM tasks t JOIN tasks d ON d.id = ANY(t.depends_on) OR d.id = t.subject_task_id
WHERE t.sprint_id = $1 AND ($2 = '' OR t.id = $2) AND t.state NOT IN ('done', 'dropped') AND d.state NOT IN ('done', 'dropped')`, at.Sprint, at.Task)
		if err != nil {
			return false, err
		}
		found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[WorkPlace])
		if err != nil {
			return false, err
		}
		next = append(next, found...)
	}
	return false, nil
}
