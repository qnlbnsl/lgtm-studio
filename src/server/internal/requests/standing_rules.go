package requests

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

const rulesTopic = "permission_rules"

// lockRuleChanges orders rule creation and removal with answers that use the project's rules.
func lockRuleChanges(ctx context.Context, tx *store.Tx, projectID string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-permission-rules:' || $1, 0))", projectID)
	return err
}

// lockRuleAnswers keeps the rules active until any answer they give is committed.
func lockRuleAnswers(ctx context.Context, tx *store.Tx, projectID string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(hashtextextended('lgtm-permission-rules:' || $1, 0))", projectID)
	return err
}

// WatchRules sends the project's active rules, followed by additions and withdrawals.
func (s *Service) WatchRules(ctx context.Context, req *connect.Request[webv1.WatchRulesRequest], stream *connect.ServerStream[webv1.WatchRulesResponse]) error {
	projectID := req.Msg.GetProjectId()
	if !requestID.MatchString(projectID) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("The project identifier is invalid."))
	}
	source := watch.Source[*webv1.PermissionRule]{
		Topic: rulesTopic, Scope: projectID,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*webv1.PermissionRule, error) {
			return readActiveRules(ctx, tx, projectID, "")
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*webv1.PermissionRule, bool, error) {
			rules, err := readActiveRules(ctx, tx, projectID, id)
			if err != nil || len(rules) == 0 {
				return nil, false, err
			}
			return rules[0], true, nil
		},
	}
	return serveWatch(ctx, s, source, func(message watch.Message[*webv1.PermissionRule]) *webv1.WatchRulesResponse {
		response := &webv1.WatchRulesResponse{Position: &webv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &webv1.WatchRulesResponse_All{All: &webv1.PermissionRuleList{Rules: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &webv1.WatchRulesResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &webv1.WatchRulesResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		return response
	}, stream.Send)
}

const activeRule = `removed_at IS NULL AND NOT EXISTS (
    SELECT FROM projects p WHERE p.id = permission_rules.project_id AND p.deleted)`

func readActiveRules(ctx context.Context, tx *store.ReadTx, projectID, ruleID string) ([]*webv1.PermissionRule, error) {
	rows, err := tx.Query(ctx, `
SELECT id, allow, action, match_kind, match_text, tool_server, created_at, from_request_id
FROM permission_rules
WHERE project_id = $1 AND ($2 = '' OR id = $2) AND `+activeRule+`
ORDER BY created_at, id`, projectID, ruleID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.PermissionRule, error) {
		var r rule
		var action int16
		var created time.Time
		var from string
		if err := row.Scan(&r.id, &r.allow, &action, &r.kind, &r.text, &r.toolServer, &created, &from); err != nil {
			return nil, err
		}
		r.action = linkv1.RequestAction(action)
		return &webv1.PermissionRule{
			Id: r.id, ProjectId: projectID, Allow: r.allow, Match: r.publicMatch(),
			CreatedAt: timestamppb.New(created), FromRequestId: from,
		}, nil
	})
}

// RecordDeletedProjectRules publishes the remaining rules as removed in the project deletion
// write. The rules stay stored so earlier requests can still refer to them.
func RecordDeletedProjectRules(ctx context.Context, tx *store.Tx, projectID string) error {
	if err := lockRuleChanges(ctx, tx, projectID); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id FROM permission_rules WHERE project_id = $1 AND removed_at IS NULL ORDER BY id`, projectID)
	if err != nil {
		return err
	}
	changes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.ChangeRef, error) {
		ref := store.ChangeRef{Topic: rulesTopic, Scope: projectID, Change: store.Removed}
		err := row.Scan(&ref.Key)
		return ref, err
	})
	if err != nil {
		return err
	}
	return tx.RecordRemovals(changes)
}

// RemoveRule withdraws a standing rule and records the removal for the project's watch.
func (s *Service) RemoveRule(ctx context.Context, req *connect.Request[webv1.RemoveRuleRequest]) (*connect.Response[webv1.RemoveRuleResponse], error) {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, writeError(store.ErrInvalidRequestKey)
	}
	projectID, ruleID := req.Msg.GetProjectId(), req.Msg.GetRuleId()
	if !requestID.MatchString(projectID) || !requestID.MatchString(ruleID) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("The project or rule identifier is invalid."))
	}
	fingerprint, err := proto.MarshalOptions{Deterministic: true}.Marshal(req.Msg)
	if err != nil {
		return nil, writeError(err)
	}
	const version = 1
	receipt := store.Request{
		Key: keys[0], Caller: requestOwner, Procedure: lgtmv1connect.RequestServiceRemoveRuleProcedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
	_, err = s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := lockRuleChanges(ctx, tx, projectID); err != nil {
			return nil, err
		}
		updated, err := tx.Exec(ctx, `
UPDATE permission_rules SET removed_at = transaction_timestamp()
WHERE project_id = $1 AND id = $2 AND `+activeRule, projectID, ruleID)
		if err != nil || updated.RowsAffected() == 0 {
			return nil, err
		}
		return nil, tx.RecordOnce(store.ChangeRef{Topic: rulesTopic, Scope: projectID, Key: ruleID, Change: store.Removed})
	})
	if err != nil {
		return nil, writeError(err)
	}
	return connect.NewResponse(&webv1.RemoveRuleResponse{}), nil
}
