package modelpolicy

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// GrantModelOverride issues authority only through an authenticated structured control.
// Neither natural-language text nor a machine or agent credential is an authority surface.
func (s *Service) GrantModelOverride(ctx context.Context, req *connect.Request[v1.GrantModelOverrideRequest]) (*connect.Response[v1.GrantModelOverrideResponse], error) {
	var actor string
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var e error
		actor, e = s.authorize(ctx, tx, req.Msg.GetScope().GetPolicyScope(), true)
		return e
	})
	if err != nil {
		return nil, publicError(err)
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, publicError(store.ErrInvalidRequestKey)
	}
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(req.Msg)
	if err != nil || len(data) > 4096 {
		return nil, publicError(invalid)
	}
	digest := sha256.Sum256(data)
	reply, err := s.options.Store.WriteOnce(ctx, store.Request{Caller: actor, Key: keys[0], Procedure: lgtmv1connect.AgentServiceGrantModelOverrideProcedure, ReceiptSafe: true, FingerprintVersion: 1, Fingerprints: map[int16][]byte{1: digest[:]}}, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		actor, err := s.authorize(ctx, tx, req.Msg.GetScope().GetPolicyScope(), true)
		if err != nil {
			return nil, err
		}
		if err = Lock(ctx, tx); err != nil {
			return nil, err
		}
		if err = s.validateGrantSurface(ctx, tx, req.Msg); err != nil {
			return nil, err
		}
		id, err := store.NewID()
		if err != nil {
			return nil, err
		}
		var now time.Time
		if err = tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&now); err != nil {
			return nil, err
		}
		g := &v1.ModelOverrideGrant{Id: id, UserId: actor, Scope: proto.CloneOf(req.Msg.Scope), Selection: proto.CloneOf(req.Msg.Selection), AllowSameVendorReview: req.Msg.AllowSameVendorReview, AuthoritySurface: req.Msg.AuthoritySurface, ThreadAgentId: req.Msg.ThreadAgentId, UserMessageItem: req.Msg.UserMessageItem, IssuedAt: timestamppb.New(now), ExpiresAt: timestamppb.New(now.Add(time.Hour))}
		encoded, err := proto.Marshal(g)
		if err != nil {
			return nil, err
		}

		var classification uint64
		if g.Scope.TaskId != "" {
			if err = tx.QueryRow(ctx, "SELECT classification_revision FROM tasks WHERE id=$1", g.Scope.TaskId).Scan(&classification); err != nil {
				return nil, err
			}
		}
		if _, err = tx.Exec(ctx, "INSERT INTO model_policy_grants(id,grant_record,thread_agent_id,user_message_item,classification_revision) VALUES($1,$2,$3,$4,$5)", id, encoded, g.ThreadAgentId, g.UserMessageItem, classification); err != nil {
			return nil, err
		}
		return proto.Marshal(&v1.GrantModelOverrideResponse{Grant: g})
	})
	if err != nil {
		return nil, publicError(err)
	}
	out := &v1.GrantModelOverrideResponse{}
	if err = proto.Unmarshal(reply, out); err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(out), nil
}

func (s *Service) validateGrantSurface(ctx context.Context, q Querier, r *v1.GrantModelOverrideRequest) error {
	scope := r.GetScope()
	if scope == nil || scope.PolicyScope == nil || (scope.TaskId == "") == (scope.ProjectStartId == "") {
		return invalid
	}
	kind, _, project, repository, err := s.checkScope(ctx, q, scope.PolicyScope)
	if err != nil {
		return err
	}
	if scope.TaskId != "" {
		var saved string
		if err = q.QueryRow(ctx, "SELECT project_id FROM tasks WHERE id=$1", scope.TaskId).Scan(&saved); err != nil {
			return invalid
		}
		if kind != "project" || saved != project {
			return denied
		}
	} else {
		if kind != "repository" || scope.RepositoryId == "" || scope.RepositoryId != repository || scope.CreationIntentId == "" || scope.CreationIntentId != scope.ProjectStartId {
			return invalid
		}
		var live bool
		if err = q.QueryRow(ctx, `SELECT expires_at>transaction_timestamp() AND consumed_assignment_id IS NULL FROM model_policy_project_intents WHERE id=$1 AND repository_id=$2`, scope.CreationIntentId, repository).Scan(&live); err != nil || !live {
			return denied
		}
	}
	if r.AllowSameVendorReview && scope.ReviewedSubjectId == "" {
		return invalid
	}
	if r.Selection == nil && !r.AllowSameVendorReview {
		return invalid
	}
	if r.Selection != nil {
		c := r.Selection
		if c.Effort != effort(c.EffortId) || c.LaunchTier != v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD {
			return invalid
		}
		approved := false
		for _, h := range s.catalog().HarnessModels {
			if h.Harness == c.Harness && h.ModelID == c.ModelId && h.Canonical == c.CanonicalModel {
				approved = slices.Contains(h.Efforts, c.EffortId) && slices.Contains(h.Tiers, "standard")
			}
		}
		if !approved {
			return invalid
		}
	}
	switch r.AuthoritySurface {
	case v1.ModelGrantSurface_MODEL_GRANT_SURFACE_TASK_MODEL_CARD:
		if scope.TaskId == "" || r.ThreadAgentId != "" || r.UserMessageItem != 0 {
			return invalid
		}
	case v1.ModelGrantSurface_MODEL_GRANT_SURFACE_USER_MESSAGE:
		if r.ThreadAgentId == "" || r.UserMessageItem == 0 {
			return invalid
		}
		var threadProject, origin, kind string
		if err = q.QueryRow(ctx, `SELECT a.project_id,i.origin,i.kind FROM agents a JOIN thread_items i ON i.agent_id=a.id WHERE a.id=$1 AND i.number=$2`, r.ThreadAgentId, r.UserMessageItem).Scan(&threadProject, &origin, &kind); err != nil {
			return invalid
		}
		if kind != "user" || origin != "owner" {
			return denied
		}
		if project != "" && threadProject != project {
			return denied
		}
		if project == "" {
			var repo string
			if err = q.QueryRow(ctx, "SELECT repository_id FROM projects WHERE id=$1", threadProject).Scan(&repo); err != nil || repo != repository {
				return denied
			}
		}
	default:
		return denied
	}
	return nil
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
	if g.Scope.TaskId != r.TaskID || g.Scope.TaskId == "" && g.Scope.ProjectStartId != r.LaunchID || g.Scope.ReviewedSubjectId != "" && g.Scope.ReviewedSubjectId != r.Request.ReviewedSubjectID {
		return nil, denied
	}
	kind, _, project, repository, err := s.checkScope(ctx, tx, g.Scope.PolicyScope)
	if err != nil {
		return nil, err
	}
	if kind == "project" && r.Request.ProjectID != project || kind == "repository" && r.Request.RepositoryID != repository {
		return nil, denied
	}
	r.Request.GrantID = g.Id
	r.Request.ExactChoice = nil
	r.Request.ReviewException = nil
	if c := g.Selection; c != nil {
		r.Request.LocalChoice = nil
		r.Request.ExactChoice = &md.Rung{ID: g.Id, Harness: c.Harness, ModelID: c.ModelId, Canonical: c.CanonicalModel, Effort: c.EffortId, Tier: "standard"}
	}
	if g.AllowSameVendorReview {
		r.Request.ReviewException = &md.ReviewException{GrantID: g.Id, ProjectID: project, RepositoryID: repository, SubjectID: g.Scope.ReviewedSubjectId}
	}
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
	if g.Scope.TaskId != "" {
		var current uint64
		if err = tx.QueryRow(ctx, "SELECT classification_revision FROM tasks WHERE id=$1", g.Scope.TaskId).Scan(&current); err != nil {
			return nil, err
		}
		if classification == 0 || classification != current || r.ClassificationRevision != current {
			return nil, denied
		}
	}
	var now time.Time
	if err = tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&now); err != nil {
		return nil, err
	}
	if g.RevokedAt != nil || g.ExpiresAt == nil || !now.Before(g.ExpiresAt.AsTime()) {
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

func (s *Service) RevokeModelOverride(ctx context.Context, req *connect.Request[v1.RevokeModelOverrideRequest]) (*connect.Response[v1.RevokeModelOverrideResponse], error) {
	var actor string
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var data []byte
		if err := tx.QueryRow(ctx, "SELECT grant_record FROM model_policy_grants WHERE id=$1", req.Msg.GrantId).Scan(&data); err != nil {
			return denied
		}
		g := &v1.ModelOverrideGrant{}
		if err := proto.Unmarshal(data, g); err != nil {
			return err
		}
		var err error
		actor, err = s.authorize(ctx, tx, g.Scope.PolicyScope, true)
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, publicError(store.ErrInvalidRequestKey)
	}
	digest := sha256.Sum256([]byte(req.Msg.GrantId))
	_, err = s.options.Store.WriteOnce(ctx, store.Request{Caller: actor, Key: keys[0], Procedure: lgtmv1connect.AgentServiceRevokeModelOverrideProcedure, ReceiptSafe: true, FingerprintVersion: 1, Fingerprints: map[int16][]byte{1: digest[:]}}, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		err := s.revokeGrant(ctx, tx, req.Msg.GrantId)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(&v1.RevokeModelOverrideResponse{})
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&v1.RevokeModelOverrideResponse{}), nil
}

func (s *Service) revokeGrant(ctx context.Context, tx *store.Tx, id string) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	var data []byte
	var consumed *string
	if err := tx.QueryRow(ctx, "SELECT grant_record,consumed_resolution_id FROM model_policy_grants WHERE id=$1 FOR UPDATE", id).Scan(&data, &consumed); err != nil {
		return err
	}
	g := &v1.ModelOverrideGrant{}
	if err := proto.Unmarshal(data, g); err != nil {
		return err
	}
	if _, err := s.authorize(ctx, tx, g.Scope.PolicyScope, true); err != nil {
		return err
	}
	if consumed != nil {
		return denied
	}
	if g.RevokedAt == nil {
		g.RevokedAt = timestamppb.Now()
	}
	data, err := proto.Marshal(g)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE model_policy_grants SET grant_record=$2 WHERE id=$1", g.Id, data)
	return err
}
