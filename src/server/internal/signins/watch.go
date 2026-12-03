package signins

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

var errWatchStopping = errors.New("The server is stopping.")

// WatchSignIns sends every sign-in, then each committed change.
func (s *Service) WatchSignIns(ctx context.Context, _ *connect.Request[lgtmv1.WatchSignInsRequest], stream *connect.ServerStream[lgtmv1.WatchSignInsResponse]) error {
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
	if s.follower == nil || s.sessions == nil {
		return watchError(store.ErrFeedUnavailable, false)
	}
	source := watch.Source[*lgtmv1.SignIn]{
		Topic: topic,
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.SignIn, error) {
			signIns, err := readSignIns(ctx, tx, "")
			if signIns == nil && err == nil {
				signIns = []*lgtmv1.SignIn{}
			}
			return signIns, err
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*lgtmv1.SignIn, bool, error) {
			signIns, err := readSignIns(ctx, tx, id)
			if err != nil || len(signIns) == 0 {
				return nil, false, err
			}
			return signIns[0], true, nil
		},
	}
	sentSnapshot := false
	err := watch.Serve(ctx, s.store, s.follower, source, func(ctx context.Context, message watch.Message[*lgtmv1.SignIn]) error {
		response := &lgtmv1.WatchSignInsResponse{Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &lgtmv1.WatchSignInsResponse_All{All: &lgtmv1.SignInList{SignIns: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &lgtmv1.WatchSignInsResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &lgtmv1.WatchSignInsResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		err := transport.Send(ctx, func() error { return stream.Send(response) })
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
		return publicError(err)
	}
}
