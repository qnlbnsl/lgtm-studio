package board

import (
	"context"
	"encoding/json"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func taskChecks(id, title, doneWhen string) []*acceptance.Check {
	return acceptance.Checks("task/"+id, doneWhen, title)
}

// A review is complete when it produces a verdict. Its subject owns the
// individual checks, which can remain in repair after the review finishes.
func verdictCheck(id string) []*acceptance.Check {
	return taskChecks(id, "Record an independent verdict", "")
}

func displayTaskChecks(t *webv1.Task, state, saved string) {
	if state == "dropped" {
		return
	}
	checks := taskChecks(t.Id, t.Title, t.DoneWhen)
	if t.Kind == webv1.TaskKind_TASK_KIND_REVIEW {
		checks = verdictCheck(t.Id)
		saved, _ = splitReview(saved)
	}
	switch state {
	case stateReview:
		acceptance.Set(checks, "verifying", "", t.GetCommit())
	case stateBlocked:
		acceptance.Set(checks, "blocked", "", t.GetCommit())
	case stateDone:
		if !acceptance.Restore(checks, saved) {
			acceptance.Set(checks, "legacy", "", t.GetCommit())
		}
	case stateClaimed:
		if acceptance.Restore(checks, saved) {
			acceptance.Set(checks, "repairing", "", t.GetCommit())
		}
	}
	t.Acceptance = checks
}

func saveChecks(ctx context.Context, tx *store.Tx, id string, checks []*acceptance.Check) error {
	raw, err := json.Marshal(checks)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE tasks SET acceptance_result=$2 WHERE id=$1", id, string(raw))
	return err
}

// Bind a subject verdict to the current work. Every check requires its key.
// The second result is the summary to record, which holds the findings as well.
func reviewedChecks(ctx context.Context, tx *store.Tx, review taskRow, worker string, req *linkv1.FinishTaskRequest) ([]*acceptance.Check, string, error) {
	summary := req.GetSummary()
	if review.SubjectID == nil || req.GetOutcome() != linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE {
		return nil, summary, nil
	}
	subject, found, err := readTask(ctx, tx, review.ProjectID, *review.SubjectID)
	if err != nil {
		return nil, "", err
	}
	if !found || subject.State != stateReview || subject.Holder == nil || *subject.Holder == worker {
		return nil, "", invalid("Only an independent reviewer can verify the current submission.")
	}
	checks := taskChecks(subject.ID, subject.Title, subject.DoneWhen)
	candidate := review.ID
	if subject.Commit != nil {
		candidate = *subject.Commit
	}
	pass := req.GetVerdict() == linkv1.ReviewVerdict_REVIEW_VERDICT_PASS
	findings, problems := taskFindings(req.GetFindings(), pass)
	if pass {
		acceptance.Set(checks, "verified", worker, candidate)
		// A finding is never the evidence of a check, so only the reviewer's own summary counts.
		if err := acceptance.Evidence(checks, summary); err != nil {
			problems = append(problems, evidenceRefusal(err))
		}
	}
	work := reviewedWork{Project: subject.ProjectID, Task: subject.ID, Commit: subject.revision(), Head: req.GetHeadCommit()}
	contradicted, err := recordEvidence(ctx, tx, worker, work, checks, pass)
	if err != nil {
		return nil, "", err
	}
	problems = append(problems, contradicted...)
	// One refusal names everything, so that the second try can succeed.
	if len(problems) > 0 {
		return nil, "", invalid(cut(strings.Join(problems, " "), 1024))
	}
	summary = findings + summary
	if !validText(summary, maxSummaryBytes) {
		return nil, "", invalid("The summary and the findings must be text of at most 20,480 bytes together.")
	}
	if !pass {
		acceptance.Set(checks, "repairing", worker, candidate)
		for _, c := range checks {
			c.Evidence = excerpt(summary, 1024, review.ID)
		}
	}
	return checks, summary, nil
}

func sprintChecks(ctx context.Context, q querier, sprints []*webv1.Sprint, imports map[string]bool) error {
	scopes := map[string]map[int]statementRow{}
	for _, s := range sprints {
		if imports[s.Id] {
			// The candidate carries one verdict across all import assignments.
			continue
		}
		if len(s.Statements) > 0 {
			if _, ok := scopes[s.ProjectId]; !ok {
				statements, err := readStatements(ctx, q, s.ProjectId)
				if err != nil {
					return err
				}
				scopes[s.ProjectId] = statements
			}
		}
		s.Acceptance = productChecks(s, scopes[s.ProjectId], nil)
		switch s.PhaseId {
		case "review", "handover", "done":
			if err := displayProductReview(ctx, q, s); err != nil {
				return err
			}
		}
	}
	return nil
}
