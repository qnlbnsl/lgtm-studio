package modelpolicy

import (
	"bytes"
	"connectrpc.com/connect"
	"context"
	"crypto/sha256"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
	"strings"
	"unicode/utf8"
)

func (s *Service) CreateModelProjectIntent(ctx context.Context, req *connect.Request[v1.CreateModelProjectIntentRequest]) (*connect.Response[v1.CreateModelProjectIntentResponse], error) {
	r := req.Msg
	if len(r.Goal) > 32768 || !utf8.ValidString(r.Goal) || strings.ContainsRune(r.Goal, 0) || strings.TrimSpace(r.Goal) == "" {
		return nil, publicError(invalid)
	}
	if _, err := WorkRequest(v1.AgentRole_AGENT_ROLE_PROJECT_LEAD, r.WorkArea, 0, nil); err != nil {
		return nil, publicError(invalid)
	}
	scope := scopePB("repository", r.RepositoryId)
	var actor string
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		actor, err = s.authorize(ctx, tx, scope, true)
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, publicError(store.ErrInvalidRequestKey)
	}
	data, _ := proto.MarshalOptions{Deterministic: true}.Marshal(r)
	digest := sha256.Sum256(data)
	reply, err := s.options.Store.WriteOnce(ctx, store.Request{Caller: actor, Key: keys[0], Procedure: lgtmv1connect.AgentServiceCreateModelProjectIntentProcedure, ReceiptSafe: true, FingerprintVersion: 1, Fingerprints: map[int16][]byte{1: digest[:]}}, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		actor, err := s.authorize(ctx, tx, scope, true)
		if err != nil {
			return nil, err
		}
		if _, _, _, _, err = s.checkScope(ctx, tx, scope); err != nil {
			return nil, err
		}
		id, err := store.NewID()
		if err != nil {
			return nil, err
		}
		goal := sha256.Sum256([]byte(r.Goal))
		_, err = tx.Exec(ctx, `INSERT INTO model_policy_project_intents(id,repository_id,user_id,goal_digest,work_area,expires_at) VALUES($1,$2,$3,$4,$5,transaction_timestamp()+interval '1 hour')`, id, r.RepositoryId, actor, goal[:], r.WorkArea)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(&v1.CreateModelProjectIntentResponse{IntentId: id})
	})
	if err != nil {
		return nil, publicError(err)
	}
	out := &v1.CreateModelProjectIntentResponse{}
	if err = proto.Unmarshal(reply, out); err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(out), nil
}

// ResolveProjectGranted binds the consumed grant to the exact saved creation intent.
func (s *Service) ResolveProjectGranted(ctx context.Context, tx *store.Tx, r ResolveRequest, grantID, repository, goal string, area v1.ModelWorkArea) (*v1.ModelResolution, error) {
	if err := Lock(ctx, tx); err != nil {
		return nil, err
	}
	var data []byte
	if err := tx.QueryRow(ctx, "SELECT grant_record FROM model_policy_grants WHERE id=$1", grantID).Scan(&data); err != nil {
		return nil, denied
	}
	g := &v1.ModelOverrideGrant{}
	if err := proto.Unmarshal(data, g); err != nil {
		return nil, err
	}
	if g.Scope.GetCreationIntentId() == "" || g.Scope.GetProjectStartId() != g.Scope.GetCreationIntentId() || g.Scope.GetRepositoryId() != repository {
		return nil, denied
	}
	var saved []byte
	var savedArea int32
	var consumed *string
	var live bool
	var owner string
	if err := tx.QueryRow(ctx, `SELECT goal_digest,work_area,consumed_assignment_id,expires_at>transaction_timestamp(),user_id FROM model_policy_project_intents WHERE id=$1 AND repository_id=$2 FOR UPDATE`, g.Scope.CreationIntentId, repository).Scan(&saved, &savedArea, &consumed, &live, &owner); err != nil {
		return nil, denied
	}
	digest := sha256.Sum256([]byte(goal))
	if !bytes.Equal(saved, digest[:]) || savedArea != int32(area) || owner != g.UserId || consumed != nil && *consumed != r.AssignmentID || consumed == nil && !live {
		return nil, denied
	}
	r.LaunchID = g.Scope.ProjectStartId
	r.Request.RepositoryID = repository
	out, err := s.ResolveGranted(ctx, tx, r, grantID)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, "UPDATE model_policy_project_intents SET consumed_assignment_id=$2 WHERE id=$1", g.Scope.CreationIntentId, r.AssignmentID)
	return out, err
}
