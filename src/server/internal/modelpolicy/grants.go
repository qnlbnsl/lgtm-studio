package modelpolicy

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ErrReviewChanged refuses a same-vendor review whose work or reviewer is not the one that the
// owner allowed.
var ErrReviewChanged = store.NewDomainError("The review changed after the owner allowed it.")

// ReviewPermission is what the owner allows with one same-vendor review: one version of the work and
// the reviewer that the model policy chooses for it. A change of any field ends the permission.
type ReviewPermission struct {
	Machine, Task, Subject string
	// Classification is the revision of the review task's classification.
	Classification uint64
	// Work is the version of the work and of the review's instructions, from the Board.
	Work string
	// Commit is the head of the lead's checkout for the review of a whole round, and empty for any
	// other review, whose commit Work holds. The reviewer starts from it.
	Commit                          string `json:",omitempty"`
	Harness, Model, Effort, Account string
}

// ReviewAsk is a lead's question for a same-vendor review, kept with the owner's request. A review
// without a task names its subject and its classification.
type ReviewAsk struct {
	Lead, Project, Task, Subject string
	Sprint, Label                string
	Statement                    int32
	WorkArea                     v1.ModelWorkArea
	Complexity                   linkv1.WorkerComplexity
	Capabilities                 []v1.ModelCapability
	Commit                       string
	ImageReview                  bool
	Permission                   ReviewPermission
}

// PermitReview returns the permission that the ask stands for now, on the project's machine for new
// agents. It returns ErrAssignment for a review that cannot start and when no model fits.
func (s *Service) PermitReview(ctx context.Context, tx *store.Tx, ask ReviewAsk, work string) (ReviewPermission, error) {
	if err := Lock(ctx, tx); err != nil {
		return ReviewPermission{}, err
	}
	var r ResolveRequest
	var err error
	if ask.Task != "" {
		if _, _, err = ReviewSubject(ctx, tx, ask.Project, ask.Task); err == nil {
			r, err = s.TaskRequest(ctx, tx, ask.Task)
		}
	} else if r.Request, err = WorkRequest(v1.AgentRole_AGENT_ROLE_REVIEWER, ask.WorkArea, ask.Complexity, ask.Capabilities); err == nil {
		r.Request.ProjectID, r.Request.ReviewedSubjectID = ask.Project, ask.Subject
		err = s.ReviewContext(ctx, tx, &r.Request, "")
	}
	if err != nil {
		return ReviewPermission{}, err
	}
	if err := tx.QueryRow(ctx, "SELECT coalesce(new_agents_machine_id, machine_id) FROM projects WHERE id = $1", ask.Project).Scan(&r.Request.TargetMachine); err != nil {
		return ReviewPermission{}, err
	}
	r.Request.ImageReview = ask.ImageReview
	r.Request.RunMode = "acp"
	permission, err := s.permission(ctx, tx, r, work)
	permission.Commit = ask.Commit
	return permission, err
}

// permission resolves the reviewer that a start would get with the owner's exception. It stores nothing.
func (s *Service) permission(ctx context.Context, q Querier, r ResolveRequest, work string) (ReviewPermission, error) {
	_, _, project, repository, err := s.checkScope(ctx, q, scopePB("project", r.Request.ProjectID))
	if err != nil {
		return ReviewPermission{}, err
	}
	const pending = "pending"
	r.Request.ExactChoice, r.Request.GrantID = nil, pending
	r.Request.ReviewException = &md.ReviewException{GrantID: pending, ProjectID: project, RepositoryID: repository, SubjectID: r.Request.ReviewedSubjectID}
	req, _, err := s.request(ctx, q, r.Request)
	if err != nil {
		return ReviewPermission{}, err
	}
	result, err := s.catalog().Resolve(req)
	if err != nil {
		return ReviewPermission{}, invalid
	}
	if result.Selection == nil {
		return ReviewPermission{}, ErrAssignment
	}
	if r.TaskID == "" {
		// Only a task keeps its classification. The chosen reviewer carries that of the lead's call.
		r.ClassificationRevision = 0
	}
	c := result.Selection
	return ReviewPermission{
		Machine: r.Request.TargetMachine, Task: r.TaskID, Subject: r.Request.ReviewedSubjectID, Classification: r.ClassificationRevision, Work: work,
		Harness: c.Rung.Harness, Model: c.Rung.ModelID, Effort: c.Rung.Effort, Account: c.Placement.SignInID,
	}, nil
}

// GrantSameVendorReview lets one reviewer of the author's vendor start within an hour for the
// review that the lead asked about, while its permission still holds. The caller has read the
// owner's acceptance of the request in the same write, so no text of an agent is an authority.
func (s *Service) GrantSameVendorReview(ctx context.Context, tx *store.Tx, ask ReviewAsk, work, request string) (string, error) {
	permission, err := s.PermitReview(ctx, tx, ask, work)
	if err != nil {
		return "", err
	}
	if permission != ask.Permission {
		return "", ErrReviewChanged
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	var now time.Time
	if err = tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&now); err != nil {
		return "", err
	}
	record, err := proto.Marshal(&v1.ModelOverrideGrant{
		Id: id, UserId: "owner", RequestId: request, AllowSameVendorReview: true,
		Scope:    &v1.ModelGrantScope{PolicyScope: scopePB("project", ask.Project), TaskId: permission.Task, ReviewedSubjectId: permission.Subject},
		IssuedAt: timestamppb.New(now), ExpiresAt: timestamppb.New(now.Add(time.Hour)),
	})
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(permission)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, "INSERT INTO model_policy_grants(id,grant_record,permission) VALUES($1,$2,$3)", id, record, string(data))
	return id, err
}

// ReviewSubject returns what an unfinished review task of the project reviews and the revision of
// its classification. It returns ErrAssignment for any other task.
func ReviewSubject(ctx context.Context, q Querier, project, task string) (string, uint64, error) {
	var subject string
	var classification uint64
	err := q.QueryRow(ctx, `
SELECT coalesce(subject_task_id, 'round:' || series_id || ':' || round, ''), classification_revision FROM tasks
WHERE id=$1 AND project_id=$2 AND kind=$3 AND state NOT IN ('done','dropped')`,
		task, project, int32(linkv1.TaskKind_TASK_KIND_REVIEW)).Scan(&subject, &classification)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (subject == "" || classification == 0) {
		return "", 0, ErrAssignment
	}
	return subject, classification, err
}

// GrantedCommit returns the commit that the reviewer of a round starts from with an owner's
// permission. It is empty for any other review and for an unknown grant.
func GrantedCommit(ctx context.Context, q Querier, grant string) (string, error) {
	var granted *string
	if err := q.QueryRow(ctx, "SELECT permission FROM model_policy_grants WHERE id=$1", grant).Scan(&granted); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	var allowed ReviewPermission
	if granted == nil {
		return "", nil
	}
	err := json.Unmarshal([]byte(*granted), &allowed)
	return allowed.Commit, err
}

func (s *Service) grantAuthority(ctx context.Context, q Querier, g *v1.ModelOverrideGrant) error {
	if s.options.AuthorizeUser != nil {
		return s.options.AuthorizeUser(ctx, q, g.UserId, g.Scope.PolicyScope)
	}
	// The current server has one owner and no delegated model-policy permissions.
	// An alternate permission system must provide the transaction-aware identity check.
	if s.options.Authorize != nil || g.UserId != "owner" {
		return denied
	}
	_, _, _, _, err := s.checkScope(ctx, q, g.Scope.PolicyScope)
	return err
}

// CheckGrantAuthority rechecks disclosure authority before a tool returns a saved launch receipt.
func (s *Service) CheckGrantAuthority(ctx context.Context, q Querier, id string) error {
	var data []byte
	if err := q.QueryRow(ctx, "SELECT grant_record FROM model_policy_grants WHERE id=$1", id).Scan(&data); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return denied
		}
		return err
	}
	g := &v1.ModelOverrideGrant{}
	if err := proto.Unmarshal(data, g); err != nil {
		return err
	}
	return s.grantAuthority(ctx, q, g)
}

// ResolveGranted consumes one exact, scoped grant in the command's transaction.
// Only the immutable launch-and-attempt replay may read a consumed grant again. work is the version
// of the work that the start hands to the reviewer.
func (s *Service) ResolveGranted(ctx context.Context, tx *store.Tx, r ResolveRequest, id, work string) (*v1.ModelResolution, error) {
	if err := Lock(ctx, tx); err != nil {
		return nil, err
	}
	var data []byte
	var consumed, granted *string
	if err := tx.QueryRow(ctx, "SELECT grant_record,consumed_resolution_id,permission FROM model_policy_grants WHERE id=$1 FOR UPDATE", id).Scan(&data, &consumed, &granted); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, denied
		}
		return nil, err
	}
	g := &v1.ModelOverrideGrant{}
	if err := proto.Unmarshal(data, g); err != nil {
		return nil, err
	}
	if err := s.grantAuthority(ctx, tx, g); err != nil {
		return nil, err
	}
	if !g.AllowSameVendorReview || g.Scope.ReviewedSubjectId == "" || g.Scope.TaskId != r.TaskID || g.Scope.ReviewedSubjectId != r.Request.ReviewedSubjectID {
		return nil, denied
	}
	kind, _, project, repository, err := s.checkScope(ctx, tx, g.Scope.PolicyScope)
	if err != nil {
		return nil, err
	}
	if kind != "project" || r.Request.ProjectID != project {
		return nil, denied
	}
	r.Request.GrantID = g.Id
	r.Request.ExactChoice = nil
	r.Request.ReviewException = &md.ReviewException{GrantID: g.Id, ProjectID: project, RepositoryID: repository, SubjectID: g.Scope.ReviewedSubjectId}
	if consumed != nil {
		var launch, attempt string
		if err = tx.QueryRow(ctx, "SELECT launch_id,attempt_id FROM model_policy_resolutions WHERE id=$1", *consumed).Scan(&launch, &attempt); err != nil {
			return nil, err
		}
		if r.AttemptID == "" {
			r.AttemptID = r.LaunchID
		}
		if launch != r.LaunchID || attempt != r.AttemptID {
			return nil, denied
		}
		return s.ResolveInTx(ctx, tx, r)
	}
	// A grant without a permission comes from no request that the owner accepted.
	var allowed ReviewPermission
	if granted == nil || g.RequestId == "" {
		return nil, denied
	}
	if err = json.Unmarshal([]byte(*granted), &allowed); err != nil {
		return nil, err
	}
	var now time.Time
	if err = tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&now); err != nil {
		return nil, err
	}
	if g.ExpiresAt == nil || !now.Before(g.ExpiresAt.AsTime()) {
		return nil, denied
	}
	if err = s.lockInventory(ctx, tx); err != nil {
		return nil, err
	}
	current, err := s.permission(ctx, tx, r, work)
	if err != nil {
		return nil, err
	}
	// The start takes the allowed commit, wherever the lead's checkout is now.
	current.Commit = allowed.Commit
	if current != allowed {
		return nil, ErrReviewChanged
	}
	out, err := s.ResolveInTx(ctx, tx, r)
	if err != nil {
		return nil, err
	}
	if out.Selection == nil {
		return nil, ErrAssignment
	}
	g.ConsumedResolutionId = out.Id
	data, err = proto.Marshal(g)
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, "UPDATE model_policy_grants SET grant_record=$2,consumed_resolution_id=$3 WHERE id=$1", id, data, out.Id); err != nil {
		return nil, err
	}
	if s.appliedNote != nil {
		if err = s.appliedNote(ctx, tx, g, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}
