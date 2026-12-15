package addons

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

func serveWatch[T any](ctx context.Context, s *Service, topic, scope string, read func(context.Context, *store.ReadTx) (T, error),
	send func(context.Context, watch.Message[T]) error) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
	}
	if s.follower == nil || s.sessions == nil {
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	}
	if s.shutdown != nil {
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.shutdown, func() {
			cancel(connect.NewError(connect.CodeUnavailable, errors.New("The server is stopping.")))
		})
		defer stop()
	}
	source := watch.Source[T]{
		Topic: topic,
		Scope: scope,
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]T, error) {
			record, err := read(ctx, tx)
			return []T{record}, err
		},
		Load: func(ctx context.Context, tx *store.ReadTx, _ string) (T, bool, error) {
			record, err := read(ctx, tx)
			return record, err == nil, err
		},
	}
	err := watch.Serve(ctx, s.db, s.follower, source, send)
	switch {
	case errors.Is(err, watch.ErrWatchUnauthorized):
		return connect.NewError(connect.CodeUnauthenticated, err)
	case errors.Is(err, watch.ErrAuthorizationUnavailable), errors.Is(err, store.ErrFeedUnavailable):
		return connect.NewError(connect.CodeUnavailable, err)
	case errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, err)
	default:
		return public(err)
	}
}

// Both feeds publish a consistent full snapshot, including after changes to
// widget availability. A reconnect never depends on a cached browser catalog.
func (s *Service) follow(ctx context.Context, send func(context.Context, *state, *webv1.FeedPosition) error) error {
	return serveWatch(ctx, s, topic, "", func(ctx context.Context, tx *store.ReadTx) (*state, error) {
		return read(ctx, tx)
	}, func(ctx context.Context, msg watch.Message[*state]) error {
		var d *state
		if msg.Snapshot != nil {
			d = msg.Snapshot.Records[0]
		} else if msg.Saved != nil {
			d = *msg.Saved
		} else {
			return nil
		}
		return send(ctx, d, &webv1.FeedPosition{Value: uint64(msg.Position)})
	})
}
func (s *Service) WatchCommandCenters(ctx context.Context, _ *connect.Request[webv1.WatchCommandCentersRequest], stream *connect.ServerStream[webv1.CentersUpdate]) error {
	return s.follow(ctx, func(ctx context.Context, d *state, p *webv1.FeedPosition) error {
		snapshot := homeSnapshot(d.catalog, d.centers)
		return transport.Send(ctx, func() error {
			return stream.Send(&webv1.CentersUpdate{Position: p, Change: &webv1.CentersUpdate_All{All: snapshot}})
		})
	})
}
func (s *Service) WatchAddons(ctx context.Context, _ *connect.Request[webv1.WatchAddonsRequest], stream *connect.ServerStream[webv1.AddonsUpdate]) error {
	return s.follow(ctx, func(ctx context.Context, d *state, p *webv1.FeedPosition) error {
		return transport.Send(ctx, func() error {
			return stream.Send(&webv1.AddonsUpdate{Position: p, Change: &webv1.AddonsUpdate_All{All: d.catalog}})
		})
	})
}
