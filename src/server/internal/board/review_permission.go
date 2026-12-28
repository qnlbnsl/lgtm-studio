package board

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A lead whose reviewer cannot come from another vendor asks the owner to allow the author's vendor
// (issue 2555). The question, the owner's answer and the one start hold the same version of the
// work and the same reviewer. A change of either ends the permission, and the lead asks again.

var errRevisionUnknown = invalid("LGTM Studio does not know the commit of the reviewed work, so the owner cannot allow a reviewer of the author's vendor for it.")

var errLeadHeadUnknown = invalid("The runner could not read the head of your checkout, so the owner cannot allow a reviewer for this round. Ask again.")

// workVersion is a digest of the values that make up one version of a review's work.
func workVersion(values ...any) (string, error) {
	data, err := json.Marshal(values)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

// ReviewWork returns the version of the work that a review task checks: the instructions and the
// completion checks of the review, and what the author submitted at one commit. It refuses finished
// work whose commit is unknown, because no permission can hold that.
func ReviewWork(ctx context.Context, q querier, taskID string) (string, error) {
	review, found, err := readTask(ctx, q, "", taskID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", errTaskUnknown
	}
	values := []any{review.ID, review.Title, review.Brief, review.DoneWhen, review.Files}
	if review.SubjectID == nil {
		// A round reviews its sprint, so every task of the sprint belongs to the work.
		var goal, plan string
		var endResult int64
		if err := q.QueryRow(ctx, `SELECT s.goal, s.plan, e.end_result_revision
FROM sprints s JOIN project_stages e ON e.project_id = s.project_id WHERE s.id = $1`, review.SprintID).Scan(&goal, &plan, &endResult); err != nil {
			return "", err
		}
		rows, err := q.Query(ctx, taskRowSelect+` WHERE t.sprint_id = $1 AND t.kind <> $2 AND t.state <> 'dropped' ORDER BY t.id`,
			review.SprintID, int32(linkv1.TaskKind_TASK_KIND_REVIEW))
		if err != nil {
			return "", err
		}
		tasks, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (taskRow, error) { return scanTaskRow(row) })
		if err != nil {
			return "", err
		}
		values = append(values, goal, plan, endResult)
		for _, task := range tasks {
			if task.Outcome != nil && linkv1.TaskOutcome(*task.Outcome) == linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE && task.revision() == "" {
				return "", errRevisionUnknown
			}
			values = append(values, task.ID, task.Brief, task.DoneWhen, task.Summary, task.revision())
		}
		return workVersion(values...)
	}
	subject, found, err := readTask(ctx, q, review.ProjectID, *review.SubjectID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", errTaskUnknown
	}
	if subject.revision() == "" {
		return "", errRevisionUnknown
	}
	return workVersion(append(values, subject.ID, subject.State, subject.Brief, subject.DoneWhen, subject.Summary, subject.revision())...)
}

// ImportReviewWork returns the version of the import deliverable that a team submitted and nobody
// has reviewed yet: the submission, its requirement and evidence, and the recorded scope. found is
// false when the lead has no such deliverable of the team.
func ImportReviewWork(ctx context.Context, tx *store.Tx, lead, team string) (work string, found bool, err error) {
	var project, importID, sprint, goal, evidence string
	var submission int
	err = tx.QueryRow(ctx, `
SELECT p.id, p.import_request_id, s.id, s.goal, o.number, o.text
FROM projects p JOIN teams t ON t.project_id = p.id
JOIN sprints s ON s.project_id = p.id AND s.id = ANY(t.sprint_ids)
JOIN sprint_outputs o ON o.sprint_id = s.id AND o.phase_id = 'collect'
    AND o.number = (SELECT max(number) FROM sprint_outputs WHERE sprint_id = s.id AND phase_id = 'collect')
WHERE p.lead_agent_id = $1 AND p.import_request_id IS NOT NULL AND t.id = $2 AND NOT t.deleted
    AND s.phase_id = 'verify' AND NOT p.deleted AND NOT p.archived`, lead, team).Scan(&project, &importID, &sprint, &goal, &submission, &evidence)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	exclusions, err := importExclusions(ctx, tx, project)
	if err != nil {
		return "", false, err
	}
	scope, err := importSnapshot(ctx, tx, project, sprint, acceptance.Checks("sprint/"+sprint, goal, ""), exclusions)
	if err != nil {
		return "", false, err
	}
	work, err = workVersion(importID, sprint, submission, goal, evidence, scope)
	return work, err == nil, err
}

// AskReview returns the permission that a lead asks the owner for: a reviewer of the author's
// vendor for one review task, or for the submitted deliverable of an import team.
func (b *Board) AskReview(ctx context.Context, tx *store.Tx, agentID, projectID string, req *linkv1.AskOwnerRequest) (*modelpolicy.ReviewAsk, error) {
	if b.modelPolicy == nil {
		return nil, errors.New("board: a review permission needs the model policy")
	}
	ask := &modelpolicy.ReviewAsk{
		Lead: agentID, Project: projectID, Task: req.GetTaskId(), Subject: req.GetReviewedSubjectId(),
		WorkArea: req.GetWorkArea(), Complexity: req.GetComplexity(), Capabilities: req.GetRequiredCapabilities(),
	}
	if ask.Task != "" {
		// Only the lead that can start the reviewer asks for it.
		if err := b.CheckStartTask(ctx, tx, agentID, ask.Task, "reviewer"); err != nil {
			return nil, err
		}
		review, _, err := readTask(ctx, tx, "", ask.Task)
		if err != nil {
			return nil, err
		}
		if review.SubjectID == nil {
			// The reviewer of a round reads the lead's branch, so the permission holds its head.
			if ask.Commit = req.GetHeadCommit(); !commitForm.MatchString(ask.Commit) {
				return nil, errLeadHeadUnknown
			}
		}
	}
	work, err := b.askedWork(ctx, tx, ask)
	if err != nil {
		return nil, err
	}
	ask.Permission, err = b.modelPolicy.PermitReview(ctx, tx, *ask, work)
	if author := (*modelpolicy.UnverifiedAuthor)(nil); errors.As(err, &author) {
		return nil, invalid(author.Error())
	}
	if errors.Is(err, modelpolicy.ErrAssignment) {
		return nil, invalid("No model of the author's vendor can start this review now. Check the review and the accounts of the machine.")
	}
	return ask, err
}

// AllowReview gives the lead the permission that the owner accepted, and returns its identifier.
// changed reports that the work or the reviewer is another one than the lead asked about.
func (b *Board) AllowReview(ctx context.Context, tx *store.Tx, ask *modelpolicy.ReviewAsk, requestID string) (grant string, changed bool, err error) {
	if b.modelPolicy == nil {
		return "", false, errors.New("board: a review permission needs the model policy")
	}
	work, err := b.askedWork(ctx, tx, ask)
	if err == nil {
		grant, err = b.modelPolicy.GrantSameVendorReview(ctx, tx, *ask, work, requestID)
	}
	var refusal *Refusal
	if errors.As(err, &refusal) || errors.Is(err, modelpolicy.ErrAssignment) || errors.Is(err, modelpolicy.ErrReviewChanged) {
		return "", true, nil
	}
	return grant, false, err
}

func (b *Board) askedWork(ctx context.Context, tx *store.Tx, ask *modelpolicy.ReviewAsk) (string, error) {
	if ask.Task != "" {
		return ReviewWork(ctx, tx, ask.Task)
	}
	if ask.WorkArea == webv1.ModelWorkArea_MODEL_WORK_AREA_UNSPECIFIED || ask.Complexity == linkv1.WorkerComplexity_WORKER_COMPLEXITY_UNSPECIFIED {
		return "", invalid("Name the work_area and the complexity of the review, as in start_worker.")
	}
	work, found, err := ImportReviewWork(ctx, tx, ask.Lead, ask.Subject)
	if err != nil {
		return "", err
	}
	if !found {
		return "", invalid("No import deliverable of this team waits for a review.")
	}
	return work, nil
}
