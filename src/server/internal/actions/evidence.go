package actions

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The verdicts of a review task, numbered as the Board keeps them.
var verdicts = map[int32]string{1: "pass", 2: "changes"}

// GetMergeEvidence collects what the owner sees before a merge of a project: the newest full run on
// the head of the project's branch, or else the newest full run of the branch; the verdict and the
// grade of the newest product review; and the size of the change against the merge target.
func (p *Part) GetMergeEvidence(ctx context.Context, req *connect.Request[lgtmv1.GetMergeEvidenceRequest]) (*connect.Response[lgtmv1.GetMergeEvidenceResponse], error) {
	pl := place{projectID: req.Msg.GetProjectId()}
	where, err := p.resolve(ctx, pl)
	if err != nil {
		return nil, publicError(err)
	}
	head, err := p.head(ctx, where)
	if err != nil {
		return nil, publicError(err)
	}
	response := &lgtmv1.GetMergeEvidenceResponse{Branch: where.branch, Head: head, Target: where.mergeTarget}
	if where.mergeTarget != "" {
		result, err := p.call(ctx, where.machineID, machinecalls.Request{Call: &linkv1.MachineCall{
			CheckoutPath: where.checkoutPath,
			Kind: &linkv1.MachineCall_GitDiffStat{GitDiffStat: &linkv1.GitDiffStat{
				BaseRef: where.mergeTarget, HeadRef: head,
			}},
		}})
		if err != nil {
			return nil, publicError(err)
		}
		stat := result.Reply.GetGitDiffStat()
		response.Files, response.Added, response.Deleted = stat.GetFiles(), stat.GetAdded(), stat.GetDeleted()
	}
	err = p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		run, onHead, err := newestFullRun(ctx, tx, pl.projectID, where.branch, head)
		if err != nil {
			return err
		}
		response.FullRun, response.FullRunOnHead = run, onHead
		response.Review, err = newestReview(ctx, tx, pl.projectID)
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	if p.prepareMerge != nil {
		if err := p.prepareMerge(ctx, pl.projectID); err != nil {
			return nil, publicError(err)
		}
	}
	return connect.NewResponse(response), nil
}

// PassedFullRun reports whether the newest configured full run for this branch and commit passed.
func PassedFullRun(ctx context.Context, q querier, projectID, path, branch, head string) (bool, error) {
	if !validCommit(head) {
		return false, nil
	}
	var state int32
	err := q.QueryRow(ctx, `
SELECT state FROM action_runs WHERE project_id = $1 AND path = $2 AND branch = $3 AND commit = $4 AND role = $5
ORDER BY created_at DESC, id DESC LIMIT 1`, projectID, path, branch, head, int32(lgtmv1.ActionRole_ACTION_ROLE_FULL_RUN)).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return lgtmv1.RunState(state) == lgtmv1.RunState_RUN_STATE_PASSED, err
}

// newestFullRun reads the newest full run of a project's branch on its head, or else the newest
// full run of the branch.
func newestFullRun(ctx context.Context, q querier, projectID, branch, head string) (*lgtmv1.ActionRun, bool, error) {
	var id, commit string
	err := q.QueryRow(ctx, `
SELECT id, commit FROM action_runs WHERE project_id = $1 AND role = 2 AND branch = $2
ORDER BY commit = $3 DESC, created_at DESC, id DESC LIMIT 1`, projectID, branch, head).Scan(&id, &commit)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	runs, err := readRuns(ctx, q, runFilter{runID: id})
	if err != nil || len(runs) == 0 {
		return nil, false, err
	}
	return runs[0], commit == head, nil
}

// newestReview reads the verdict and the grade of the newest finished review task of a product
// review of the project: the highest round of the newest series, and the last task of that round.
func newestReview(ctx context.Context, q querier, projectID string) (*lgtmv1.ReviewEvidence, error) {
	var sprintID string
	var round, verdict, grade int32
	err := q.QueryRow(ctx, `
SELECT s.sprint_id, t.round, t.verdict, t.grade FROM tasks t JOIN review_series s ON s.id = t.series_id
WHERE s.project_id = $1 AND s.kind = 2 AND t.verdict IS NOT NULL AND t.grade IS NOT NULL
ORDER BY s.created_at DESC, t.round DESC, t.number DESC LIMIT 1`, projectID).Scan(&sprintID, &round, &verdict, &grade)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &lgtmv1.ReviewEvidence{SprintId: sprintID, Round: uint32(round), Verdict: verdicts[verdict], Grade: uint32(grade)}, nil
}

// SetPrepareMerge selects delivery for a waiting review that has no saved delivery yet.
func (p *Part) SetPrepareMerge(prepare func(context.Context, string) error) {
	p.prepareMerge = prepare
}

// ProjectBranchHead reads the project lead's branch head for pull request delivery.
func (p *Part) ProjectBranchHead(ctx context.Context, projectID string) (string, error) {
	where, err := p.resolve(ctx, place{projectID: projectID})
	if err != nil {
		return "", err
	}
	result, err := p.call(ctx, where.machineID, machinecalls.Request{Call: &linkv1.MachineCall{
		CheckoutPath: where.checkoutPath, Kind: &linkv1.MachineCall_GitStatus{GitStatus: &linkv1.GitStatus{}},
	}})
	if err != nil {
		return "", err
	}
	status := result.Reply.GetGitStatus()
	if status.GetBranch() != where.branch || !validCommit(status.GetHead()) {
		return "", errNoHead
	}
	return status.GetHead(), nil
}
