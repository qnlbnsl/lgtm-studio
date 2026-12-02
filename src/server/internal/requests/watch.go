package requests

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

var errWatchStopping = errors.New("The server is stopping.")

// WatchRequests sends every open request and the newest 500 closed ones, then each change.
func (s *Service) WatchRequests(ctx context.Context, _ *connect.Request[webv1.WatchRequestsRequest], stream *connect.ServerStream[webv1.WatchRequestsResponse]) error {
	source := watch.Source[*webv1.Request]{
		Topic: requestsTopic, RefreshKey: refreshKey,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*webv1.Request, error) { return readPublic(ctx, tx) },
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*webv1.Request, bool, error) {
			return readOne(ctx, tx, id)
		},
	}
	return serveWatch(ctx, s, source, func(message watch.Message[*webv1.Request]) *webv1.WatchRequestsResponse {
		response := &webv1.WatchRequestsResponse{Position: &webv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &webv1.WatchRequestsResponse_All{All: &webv1.RequestList{Requests: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &webv1.WatchRequestsResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &webv1.WatchRequestsResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		return response
	}, stream.Send)
}

// WatchPermissionSettings sends the permission settings, then each change.
func (s *Service) WatchPermissionSettings(ctx context.Context, _ *connect.Request[webv1.WatchPermissionSettingsRequest], stream *connect.ServerStream[webv1.WatchPermissionSettingsResponse]) error {
	source := watch.Source[*webv1.PermissionSettings]{
		Topic: settingsTopic,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*webv1.PermissionSettings, error) {
			settings, err := ReadSettings(ctx, tx)
			if err != nil {
				return nil, err
			}
			return []*webv1.PermissionSettings{settings}, nil
		},
		Load: func(ctx context.Context, tx *store.ReadTx, _ string) (*webv1.PermissionSettings, bool, error) {
			settings, err := ReadSettings(ctx, tx)
			return settings, err == nil, err
		},
	}
	return serveWatch(ctx, s, source, func(message watch.Message[*webv1.PermissionSettings]) *webv1.WatchPermissionSettingsResponse {
		response := &webv1.WatchPermissionSettingsResponse{Position: &webv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &webv1.WatchPermissionSettingsResponse_All{
				All: &webv1.PermissionSettingsList{Settings: message.Snapshot.Records},
			}
		case message.Saved != nil:
			response.Change = &webv1.WatchPermissionSettingsResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &webv1.WatchPermissionSettingsResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		return response
	}, stream.Send)
}

// serveWatch serves one watch of the part: the session check, the end at the server's shutdown,
// and the mapping of its errors.
func serveWatch[T any, R any](ctx context.Context, s *Service, source watch.Source[T],
	respond func(watch.Message[T]) R, send func(R) error,
) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)

	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return watchError(watch.ErrWatchUnauthorized, false)
	}
	if s.watchShutdown != nil {
		if s.watchShutdown.Err() != nil {
			return watchError(errWatchStopping, false)
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.watchShutdown, func() { cancel(errWatchStopping) })
		defer stop()
	}
	if s.follower == nil {
		return watchError(store.ErrFeedUnavailable, false)
	}
	source.Authorize = func(ctx context.Context, tx *store.ReadTx) error {
		err := s.sessions.CheckInRead(ctx, tx, verifier)
		if errors.Is(err, auth.ErrNoSession) {
			return watch.ErrWatchUnauthorized
		}
		return err
	}
	sentSnapshot := false
	err := watch.Serve(ctx, s.store, s.follower, source, func(ctx context.Context, message watch.Message[T]) error {
		response := respond(message)
		err := transport.Send(ctx, func() error { return send(response) })
		if err == nil && message.Snapshot != nil {
			sentSnapshot = true
		}
		return err
	})
	return watchError(err, sentSnapshot)
}

func watchError(err error, sentSnapshot bool) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, watch.ErrWatchUnauthorized):
		if !sentSnapshot {
			return connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
		}
		return connect.NewError(connect.CodeUnauthenticated, watch.ErrWatchUnauthorized)
	case errors.Is(err, watch.ErrAuthorizationUnavailable):
		return connect.NewError(connect.CodeUnavailable, watch.ErrAuthorizationUnavailable)
	case errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, store.ErrWatchLagged)
	case errors.Is(err, store.ErrFeedUnavailable):
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	case errors.Is(err, errWatchStopping):
		return connect.NewError(connect.CodeUnavailable, errWatchStopping)
	default:
		return writeError(err)
	}
}
