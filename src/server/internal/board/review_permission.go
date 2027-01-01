package board

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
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

// AskReview returns the permission that a lead asks the owner for: a reviewer of the author's
// vendor for one review task.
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
		if err == nil && ask.Task == "" {
			_, err = tx.Exec(ctx, "UPDATE import_candidate_reviews SET reviewer_grant=$2 WHERE project_id=$1", ask.Project, grant)
		}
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
	// Only the lead of a pending candidate can request this exception.
	// Its assignment and classification are supplied by Studio at both checks.
	changed := invalid("No matching import review is waiting for a vendor exception. Retry delivery.")
	if ask.Subject != ask.Lead || len(ask.Capabilities) != 0 {
		return "", changed
	}
	var assignment, key, commit, manifest string
	var pending []byte
	err := tx.QueryRow(ctx, `SELECT c.blocked_assignment,c.input_key,c.commit_id,c.manifest,c.pending
 FROM import_candidate_reviews c JOIN projects p ON p.id=c.project_id
 WHERE p.id=$1 AND p.lead_agent_id=$2 AND p.import_status=1 AND NOT p.deleted AND NOT p.archived
 AND c.verdict='' AND c.problem='' AND c.blocked_assignment<>'' AND c.reviewer_grant=''
 AND NOT EXISTS(SELECT 1 FROM import_review_workers w WHERE w.project_id=p.id AND w.assignment_id=c.blocked_assignment)
 FOR UPDATE OF c`, ask.Project, ask.Lead).Scan(&assignment, &key, &commit, &manifest, &pending)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", changed
	}
	if err != nil {
		return "", err
	}
	var review linkv1.ImportReviewProgress
	if proto.Unmarshal(pending, &review) != nil || review.Commit != commit || review.Manifest != manifest {
		return "", changed
	}
	for _, a := range review.Assignments {
		if a.Id == assignment {
			ask.Commit, ask.Label = commit, "candidate "+commit+" · "+a.Area
			ask.WorkArea, ask.Complexity = web.ModelWorkArea_MODEL_WORK_AREA_ANY, linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH
			return projects.CandidateReviewWork(ask.Project, ask.Lead, key, assignment, pending), nil
		}
	}
	return "", changed
}
