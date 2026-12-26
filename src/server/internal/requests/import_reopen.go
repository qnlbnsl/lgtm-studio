package requests

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ReopenImportChoice opens the products checklist of an import again that closed without an answer.
// The answer waits for the import lead like the answer to any question of ask_owner.
func (s *Service) ReopenImportChoice(ctx context.Context, req *connect.Request[web.ReopenImportChoiceRequest]) (*connect.Response[web.ReopenImportChoiceResponse], error) {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, writeError(store.ErrInvalidRequestKey)
	}
	if !requestID.MatchString(req.Msg.GetProjectId()) {
		return nil, writeError(errInvalidID)
	}
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(req.Msg)
	if err != nil {
		return nil, writeError(errInternal)
	}
	receipt := store.Request{Key: keys[0], Caller: requestOwner, Procedure: lgtmv1connect.RequestServiceReopenImportChoiceProcedure, ReceiptSafe: true, FingerprintVersion: 1, Fingerprints: map[int16][]byte{1: data}}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		record, err := s.reopenProducts(ctx, tx, req.Msg.ProjectId)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(&web.ReopenImportChoiceResponse{Request: record})
	})
	if err != nil {
		return nil, writeError(err)
	}
	result := new(web.ReopenImportChoiceResponse)
	if err := proto.Unmarshal(reply, result); err != nil {
		return nil, writeError(errInternal)
	}
	return connect.NewResponse(result), nil
}

func (s *Service) reopenProducts(ctx context.Context, tx *store.Tx, project string) (*web.Request, error) {
	var id string
	var open bool
	var outcome int16
	// importForm and Finish take the same project lock.
	err := tx.QueryRow(ctx, `SELECT r.id,r.open,r.outcome FROM projects p JOIN project_stages ps ON ps.project_id=p.id
 JOIN import_choices c ON c.project_id=p.id AND c.kind='products' JOIN requests r ON r.id=c.request_id AND r.project_id=p.id
 WHERE p.id=$1 AND p.kind='import' AND p.import_extras='' AND ps.phase_id='define' AND p.import_status=1 AND NOT p.import_end_requested AND NOT p.archived AND NOT p.deleted FOR UPDATE`, project).Scan(&id, &open, &outcome)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoRequest
	}
	if err != nil {
		return nil, err
	}
	if outcome == int16(web.RequestOutcome_REQUEST_OUTCOME_ANSWERED) {
		return nil, errNotWaiting
	}
	if !open {
		if _, err := tx.Exec(ctx, "UPDATE requests SET open=true,outcome=0,closed_at=NULL WHERE id=$1", id); err != nil {
			return nil, err
		}
		if err := recordRequest(ctx, tx, link.UseFeedRefresh(ctx), id); err != nil {
			return nil, err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved}); err != nil {
			return nil, err
		}
	}
	record, found, err := readOne(ctx, tx, id)
	if err == nil && !found {
		err = errNoRequest
	}
	return record, err
}
