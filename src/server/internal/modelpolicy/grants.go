package modelpolicy

import (
	"context"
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

// GrantSameVendorReview lets one reviewer of the author's vendor start for one review task within
// an hour. The caller has read the owner's acceptance of the request in the same write, so no text
// of an agent is an authority.
func (s *Service) GrantSameVendorReview(ctx context.Context, tx *store.Tx, project, task, request string) (string, error) {
	if err := Lock(ctx, tx); err != nil {
		return "", err
	}
	subject, classification, err := ReviewSubject(ctx, tx, project, task)
	if err != nil {
		return "", err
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
		Scope:    &v1.ModelGrantScope{PolicyScope: scopePB("project", project), TaskId: task, ReviewedSubjectId: subject},
		IssuedAt: timestamppb.New(now), ExpiresAt: timestamppb.New(now.Add(time.Hour)),
	})
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, "INSERT INTO model_policy_grants(id,grant_record,classification_revision) VALUES($1,$2,$3)", id, record, classification)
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
// Only the immutable launch-and-attempt replay may read a consumed grant again.
func (s *Service) ResolveGranted(ctx context.Context, tx *store.Tx, r ResolveRequest, id string) (*v1.ModelResolution, error) {
	if err := Lock(ctx, tx); err != nil {
		return nil, err
	}
	var data []byte
	var consumed *string
	var classification uint64
	if err := tx.QueryRow(ctx, "SELECT grant_record,consumed_resolution_id,classification_revision FROM model_policy_grants WHERE id=$1 FOR UPDATE", id).Scan(&data, &consumed, &classification); err != nil {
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
	if !g.AllowSameVendorReview || g.Scope.TaskId == "" || g.Scope.TaskId != r.TaskID || g.Scope.ReviewedSubjectId != r.Request.ReviewedSubjectID {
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
	var current uint64
	if err = tx.QueryRow(ctx, "SELECT classification_revision FROM tasks WHERE id=$1", g.Scope.TaskId).Scan(&current); err != nil {
		return nil, err
	}
	if classification == 0 || classification != current || r.ClassificationRevision != current {
		return nil, denied
	}
	var now time.Time
	if err = tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&now); err != nil {
		return nil, err
	}
	if g.ExpiresAt == nil || !now.Before(g.ExpiresAt.AsTime()) {
		return nil, denied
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
