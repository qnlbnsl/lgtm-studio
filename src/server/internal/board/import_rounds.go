package board

import (
	"context"
	"fmt"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

// The board owns the evidence and phase transition. Reviews owns the scoring,
// history and budget. Both writes share the transaction that consumes the turn.
const (
	ReviewMajor   = 150
	ReviewBlocker = 400
)

type ImportRound struct {
	Project, Sprint, Worker, Summary string
	Submission, Statement            int
	Pass                             bool
	Findings                         []*linkv1.Finding
}

type ImportRounds interface {
	RecordImportRound(context.Context, *store.Tx, ImportRound) (pauseReason string, err error)
}

func (b *Board) SetImportRounds(r ImportRounds) { b.importRounds = r }

// Import reviewers work read-only in the integrated checkout. Apply the
// sprint's vendor policy without redirecting them to the author's branch.
func ImportReviewVendor(ctx context.Context, tx *store.Tx, sprint, subject string) (ReviewStart, error) {
	settings, err := sprintSettings(ctx, tx, sprint)
	if err != nil {
		return ReviewStart{}, err
	}
	agent, err := ReadAgent(ctx, tx, subject)
	if err != nil {
		return ReviewStart{}, err
	}
	registry, err := selection.ForProject(ctx, tx, agent.ProjectID)
	if err != nil {
		return ReviewStart{}, err
	}
	return ReviewStart{Rule: settings.GetReviewVendor(), SubjectVendor: registry.Vendor(agent.Harness, agent.ModelID)}, nil
}

// Record the actual independent assignment at completion. A queued task would
// be claimable by a second reviewer and would prevent Verify from completing.
func (r ImportRound) RecordTask(ctx context.Context, tx *store.Tx, series string, round int) (string, error) {
	worker, err := ReadAgent(ctx, tx, r.Worker)
	if err != nil {
		return "", err
	}
	if worker.ProjectID != r.Project || worker.Role != "reviewer" {
		return "", invalid("The import reviewer is no longer assigned.")
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	var n int
	if err = tx.QueryRow(ctx, "UPDATE sprints SET last_task_number=last_task_number+1 WHERE id=$1 RETURNING last_task_number", r.Sprint).Scan(&n); err != nil {
		return "", err
	}
	verdict := linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES
	if r.Pass {
		verdict = linkv1.ReviewVerdict_REVIEW_VERDICT_PASS
	}
	outcome := linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE
	_, err = tx.Exec(ctx, `INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,added_by_owner,
 completed_by_agent_id,series_id,round,verdict,outcome,summary,read_only_boundary)
 VALUES($1,$2,$3,$4,$5,$6,3,$7,$8,'Check the agreed deliverable against independent evidence.',2,'done',false,$9,$10,$11,$12,$13,$14,true)`,
		id, r.Project, r.Sprint, n, fmt.Sprintf("Review deliverable %d · round %d", r.Statement, round), fmt.Sprintf("Verify submission %d against the approved import inventory.", r.Submission), []string{}, []string{}, worker.ID, series, round, int32(verdict), int32(outcome), r.Summary)
	if err != nil {
		return "", err
	}
	if err = addEvent(ctx, tx, id, event{kind: webv1.TaskEventKind_TASK_EVENT_KIND_FINISHED, agent: &worker, outcome: &outcome, withSeat: true}); err != nil {
		return "", err
	}
	return id, recordTask(ctx, tx, id)
}
