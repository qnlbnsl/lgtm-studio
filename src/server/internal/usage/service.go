package usage

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Service answers UsageService and applies the usage reports of the machines.
type Service struct {
	// The calls of findings answer unimplemented until the findings item of part 4 lands.
	lgtmv1connect.UnimplementedUsageServiceHandler
	store         *store.Store
	sessions      *auth.Sessions
	follower      *store.Follower
	watchShutdown context.Context
}

// NewService creates the Usage service for one server.
func NewService(db *store.Store, sessions *auth.Sessions, follower *store.Follower, shutdown context.Context) *Service {
	return &Service{store: db, sessions: sessions, follower: follower, watchShutdown: shutdown}
}

var errFindingMissing = store.NewDomainError("The usage finding does not exist.")

// GetUsage returns the recorded tokens and estimated prices of a half-open period, grouped by one
// dimension. The browser passes the bounds of the period in its own time zone.
func (s *Service) GetUsage(ctx context.Context, req *connect.Request[webv1.GetUsageRequest]) (*connect.Response[webv1.GetUsageResponse], error) {
	query, err := checkUsageRequest(req.Msg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	var response *webv1.GetUsageResponse
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var scope *findingScope
		if query.findingID != nil {
			var err error
			if scope, err = s.findingTurns(ctx, tx, *query.findingID); err != nil {
				return err
			}
		}
		response, err = readUsage(ctx, tx, query, scope)
		return err
	})
	if err != nil {
		return nil, usageReadError(err)
	}
	return connect.NewResponse(response), nil
}

// findingTurns returns the turns that a finding references. Findings are not recorded yet, so every
// finding is unknown.
func (s *Service) findingTurns(context.Context, *store.ReadTx, string) (*findingScope, error) {
	return nil, errFindingMissing
}

func usageReadError(err error) error {
	var dbErr *store.Error
	switch {
	case errors.Is(err, errFindingMissing):
		return connect.NewError(connect.CodeNotFound, errFindingMissing)
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, errors.New("The request was canceled."))
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, errors.New("The request timed out."))
	case errors.As(err, &dbErr) && dbErr.Retryable():
		return connect.NewError(connect.CodeAborted, errors.New("The database was busy, retry the request."))
	default:
		return connect.NewError(connect.CodeUnavailable, errors.New("The server cannot reach its database, try again."))
	}
}
