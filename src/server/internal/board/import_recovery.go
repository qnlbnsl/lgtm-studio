package board

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A failed start can still hold the checkout or be waiting for automatic
// resume. Keep the claim until the runner has released the writer.
const importHolderReleased = "a.state IN ('stopped','failed') AND NOT a.holds_folder AND a.resume_mark IS NULL"

func checkImportTransfer(ctx context.Context, q querier, task taskRow, workerID string) error {
	if task.State == stateBlocked && deref(task.Holder) == workerID {
		return checkReady(ctx, q, task)
	}
	// Serialize the decision with a restart on the holder's machine. A
	// resumed assignment must still hold this task when it starts.
	var released bool
	err := q.QueryRow(ctx, `SELECT `+importHolderReleased+` FROM tasks t JOIN agents a ON a.id=t.holder_agent_id
WHERE t.id=$1 AND t.state=$2 AND a.id=$3
FOR UPDATE OF t SKIP LOCKED FOR SHARE OF a SKIP LOCKED`, task.ID, task.State, task.Holder).Scan(&released)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if !released {
		return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_HELD,
			"Wait for the holder of import task "+task.label()+" to finish or stop and release the checkout. Keep the original task and its files together.")
	}
	return checkReady(ctx, q, task)
}

const importRecoverySteps = "Use list_tasks and read_task before adding work. Keep each original task_id. For a released claim, use start_worker with task_id or assign_task. Wait for any current writer to finish or stop and release the checkout. If only evidence is missing, check the existing work and resubmit it for independent review without rebuilding it."

// Read live records so that a team taking over an existing import also sees
// claims left behind before an upgrade. Keep these ahead of long inventories.
func importOpenTasks(ctx context.Context, q querier, sprintID, workerID string, limit int) (string, error) {
	rows, err := q.Query(ctx, `
SELECT s.number, t.number, t.id, t.title, t.state, coalesce(t.holder_agent_id,''),
       coalesce(`+importHolderReleased+`, false), coalesce(a.branch,l.branch,''), coalesce(t.commit,''),
       coalesce((SELECT r.id FROM tasks r WHERE r.subject_task_id=t.id AND r.state='done' AND r.verdict=$2 ORDER BY r.number DESC LIMIT 1),'')
FROM tasks t JOIN sprints s ON s.id=t.sprint_id
LEFT JOIN agents a ON a.id=t.holder_agent_id LEFT JOIN agents l ON l.id=a.started_by_agent_id
WHERE t.sprint_id=$1 AND t.state NOT IN ('done','dropped')
  AND ($3='' OR t.holder_agent_id=$3)
ORDER BY (t.state IN ('claimed','blocked')) DESC,coalesce(`+importHolderReleased+`, false) DESC,t.number LIMIT 32`,
		sprintID, int32(linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES), workerID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var text strings.Builder
	for rows.Next() {
		var sprint, number int
		var id, title, state, holder, branch, commit, changes string
		var released bool
		if err := rows.Scan(&sprint, &number, &id, &title, &state, &holder, &released, &branch, &commit, &changes); err != nil {
			return "", err
		}
		if text.Len() == 0 {
			text.WriteString(importRecoverySteps + "\n")
		}
		fmt.Fprintf(&text, "Task %d.%d (%s), %s", sprint, number, id, state)
		if state == stateClaimed || state == stateBlocked {
			status := "wait for release"
			if released {
				status = "released"
			}
			fmt.Fprintf(&text, " by %s (%s)", holder, status)
		}
		if changes != "" && state != stateReview {
			text.WriteString(", read_task for changes requested in " + changes)
		}
		if commit != "" {
			text.WriteString(", commit " + commit)
		}
		if branch != "" {
			text.WriteString(", branch " + branch)
		}
		text.WriteString(", " + title + "\n")
		if text.Len() >= limit {
			break
		}
	}
	return cut(text.String(), limit), rows.Err()
}

// ImportWorkerRecovery names the current sprint lead, which may differ
// from the worker's original lead after a takeover.
func ImportWorkerRecovery(ctx context.Context, q querier, workerID string) (lead, text string, err error) {
	var sprint string
	err = q.QueryRow(ctx, `SELECT t.sprint_id FROM tasks t JOIN projects p ON p.id=t.project_id
WHERE t.holder_agent_id=$1 AND t.state IN ('claimed','blocked') AND p.import_request_id IS NOT NULL
ORDER BY (t.state='claimed') DESC,t.number LIMIT 1`, workerID).Scan(&sprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	lead, err = sprintTeam(ctx, q, sprint)
	if err != nil {
		return "", "", err
	}
	text, err = importOpenTasks(ctx, q, sprint, workerID, 4096)
	return lead, text, err
}

func importRepairBrief(ctx context.Context, q querier, task taskRow) (string, error) {
	if task.State != stateClaimed && task.State != stateBlocked {
		return "", nil
	}
	var previous string
	if task.HolderEnded && task.Kind != linkv1.TaskKind_TASK_KIND_REVIEW {
		var branch string
		var counted bool
		// The review counts a holder that delivered work or shares the checkout. The unsubmitted work of
		// another holder is reused only on its own branch, where the review counts that holder too.
		if err := q.QueryRow(ctx, `SELECT coalesce(a.branch,l.branch,''), a.branch IS NULL OR $3 NOT IN (1,4) OR EXISTS (SELECT FROM task_events e
    WHERE e.task_id=$2 AND e.agent_id=a.id AND e.kind=5 AND (e.outcome=1 OR e.commit IS NOT NULL))
FROM agents a LEFT JOIN agents l ON l.id=a.started_by_agent_id WHERE a.id=$1`, task.Holder, task.ID, int32(task.Kind)).Scan(&branch, &counted); err != nil {
			return "", err
		}
		switch {
		case branch == "":
		case counted:
			previous = "Inspect the previous holder's branch " + branch + " for work to reuse before making changes.\n"
		default:
			previous = "The previous holder submitted no work. If you do not work on its branch " + branch + ", take nothing from it, because the review would not know its author. Your lead can start a builder on that branch.\n"
		}
	}
	var review, summary string
	err := q.QueryRow(ctx, `SELECT id,summary FROM tasks WHERE subject_task_id=$1 AND state='done' AND verdict=$2
ORDER BY number DESC LIMIT 1`, task.ID, int32(linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES)).Scan(&review, &summary)
	if errors.Is(err, pgx.ErrNoRows) {
		return previous, nil
	}
	if err != nil {
		return "", err
	}
	submission := "the existing work"
	if task.Commit != nil {
		submission = "commit " + *task.Commit
	}
	return previous + "Check " + submission + " against the requested changes. If only evidence is missing, collect it and resubmit the same work for independent review. Read the full findings with read_task on " + review + ".\n" + cut(summary, 2048) + "\n", nil
}
