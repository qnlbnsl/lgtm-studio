package teams

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// stallNotice is the notice of a worker that is working and has stored no output for the stall's
// time. The Agents part's stall watch notices the stall, once in each turn.
func stallNotice(who string, stall time.Duration) string {
	return who + " has written nothing for " + stallSpan(stall) + "."
}

// stallSpan writes the stall's time in whole minutes, or in seconds when it is shorter than a
// minute or not a whole number of minutes.
func stallSpan(stall time.Duration) string {
	if stall >= time.Minute && stall%time.Minute == 0 {
		minutes := int64(stall / time.Minute)
		if minutes == 1 {
			return "1 minute"
		}
		return strconv.FormatInt(minutes, 10) + " minutes"
	}
	seconds := max(int64(stall/time.Second), 1)
	if seconds == 1 {
		return "1 second"
	}
	return strconv.FormatInt(seconds, 10) + " seconds"
}

// StallWatched stores the notice of one event of the stall watch for the lead that hears of it. It
// runs in the sweep's write, which holds the lock of the machine. Stage 2, part 9, sprint D.
func (n *Notices) StallWatched(ctx context.Context, tx *store.Tx, event agents.StallEvent) error {
	worker, err := agents.WorkerOf(ctx, tx, event.LeadID, event.AgentID)
	if err != nil {
		return err
	}
	who := worker.Name + " (" + roleLabel(worker.Role) + ")"
	if event.Kind == agents.StallLeadSilent || event.Kind == agents.StallTeamClosed {
		who = worker.Name
	}
	var task board.TaskRef
	switch event.Kind {
	case agents.StallAssignedNotStarted:
		if task, err = taskRef(ctx, tx, event.TaskID); err != nil {
			return err
		}
	case agents.StallReplaced:
		if event.TaskID != "" {
			if task, err = taskRef(ctx, tx, event.TaskID); err != nil {
				return err
			}
		}
	}
	var team string
	if event.Kind == agents.StallTeamClosed {
		err := tx.QueryRow(ctx, "SELECT name FROM teams WHERE id = $1", event.AgentID).Scan(&team)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	text := stallEventText(event, who, task, team)
	if text == "" {
		return nil
	}
	if n.importBoard == nil || event.Kind == agents.StallTeamClosed {
		return nil
	}
	return n.importBoard.WorkerEvent(ctx, tx, event.AgentID, event.LeadID, event.TaskID, "", text, linkv1.PostKind_POST_KIND_BLOCKED)
}

// taskRef reads the label and title of a task.
func taskRef(ctx context.Context, tx *store.Tx, taskID string) (board.TaskRef, error) {
	ref := board.TaskRef{ID: taskID}
	var sprint, number int
	err := tx.QueryRow(ctx, `
SELECT s.number, t.number, t.title FROM tasks t JOIN sprints s ON s.id = t.sprint_id WHERE t.id = $1`, taskID).
		Scan(&sprint, &number, &ref.Title)
	if errors.Is(err, pgx.ErrNoRows) {
		return board.TaskRef{}, nil
	}
	ref.Label = strconv.Itoa(sprint) + "." + strconv.Itoa(number)
	return ref, err
}

// stallEventText composes the server's fixed notice of one event of the stall watch. who names the
// agent, task the event's task when it has one, and team the name of a closed team. An unknown
// event has no notice.
func stallEventText(event agents.StallEvent, who string, task board.TaskRef, team string) string {
	switch event.Kind {
	case agents.StallLeadSilent:
		return stallNotice(who, event.Silence)
	case agents.StallAssignedNotStarted:
		if task.Label == "" {
			return ""
		}
		return who + " has not started on task " + task.Label + ", " + task.Title + ", " + stallSpan(event.Silence) +
			" after it got it."
	case agents.StallReplaced:
		text := who + " stalled " + strconv.Itoa(event.Stalls) + " times in a row, so LGTM Studio stopped it"
		if task.Label != "" {
			return text + " and returned task " + task.Label + ", " + task.Title + ", to the queue."
		}
		return text + "."
	case agents.StallTeamClosed:
		if team == "" {
			team = "The team of " + who
		}
		return team + " was idle for " + stallSpan(event.Silence) + " with no queued or claimed task, so LGTM Studio " +
			"stopped its agents. Its branch stays."
	default:
		return ""
	}
}

// RequeueHeldTask returns the claimed task of a worker that the stall watch replaced to the queue,
// so that another worker can claim it, and returns its identifier. A worker without a claimed task
// returns an empty identifier. It records the change of the task and of its sprint, as the Board
// part records its own changes. The caller's write holds the lock of the machine.
// A stop request can still be in flight. Imports keep the claim for explicit
// reassignment once the runner confirms that the checkout is free.
func RequeueHeldTask(ctx context.Context, tx *store.Tx, workerID string) (string, error) {
	var taskID, projectID, sprintID, repositoryID string
	err := tx.QueryRow(ctx, `
UPDATE tasks t SET state = 'queued', holder_agent_id = NULL
FROM sprints s, projects p
WHERE s.id = t.sprint_id AND t.holder_agent_id = $1 AND t.state = 'claimed'
    AND p.id = t.project_id AND p.import_request_id IS NULL
RETURNING t.id, t.project_id, t.sprint_id, s.repository_id`, workerID).Scan(&taskID, &projectID, &sprintID, &repositoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	for _, change := range []store.ChangeRef{
		{Topic: "tasks", Scope: projectID, Key: taskID, Change: store.Saved},
		{Topic: "sprints", Scope: projectID, Key: sprintID, Change: store.Saved},
		{Topic: "repository_sprints", Scope: repositoryID, Key: sprintID, Change: store.Saved},
	} {
		if err := tx.RecordOnce(change); err != nil {
			return "", err
		}
	}
	return taskID, nil
}
