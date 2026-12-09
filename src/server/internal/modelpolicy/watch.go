package modelpolicy

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// Source watches all evidence that can alter a scoped projection. Each update reloads the
// complete dependent view in one snapshot, including masked local settings.
func (s *Service) Source(r *v1.WatchModelDefaultsRequest) watch.Source[*v1.ResolvedModelDefaults] {
	return watch.Source[*v1.ResolvedModelDefaults]{Topic: Topic, Matches: func(row store.FeedRow) bool {
		switch row.Topic {
		case Topic, "service_settings", "projects", "repositories", "harness_choices", "harness_settings", "sign_ins", "sign_in_machines", "usage_accounts", "machines":
			return true
		}
		return false
	}, Authorize: func(ctx context.Context, tx *store.ReadTx) error {
		_, err := s.authorize(ctx, tx, r.Scope, false)
		if errors.Is(err, unauthenticated) {
			return watch.ErrWatchUnauthorized
		}
		return err
	}, Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*v1.ResolvedModelDefaults, error) {
		v, err := s.View(ctx, tx, r)
		return []*v1.ResolvedModelDefaults{v}, err
	}, Load: func(ctx context.Context, tx *store.ReadTx, _ string) (*v1.ResolvedModelDefaults, bool, error) {
		v, err := s.View(ctx, tx, r)
		return v, err == nil, err
	}}
}
func (s *Service) WatchModelDefaults(ctx context.Context, r *connect.Request[v1.WatchModelDefaultsRequest], stream *connect.ServerStream[v1.WatchModelDefaultsResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	if s.options.Follower == nil {
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	}
	if s.options.Shutdown != nil {
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.options.Shutdown, func() { cancel(store.ErrFeedUnavailable) })
		defer stop()
	}
	err := watch.Serve(ctx, s.options.Store, s.options.Follower, s.Source(r.Msg), func(ctx context.Context, m watch.Message[*v1.ResolvedModelDefaults]) error {
		out := &v1.WatchModelDefaultsResponse{Position: &v1.FeedPosition{Value: uint64(m.Position)}}
		if m.Snapshot != nil {
			out.Change = &v1.WatchModelDefaultsResponse_All{All: &v1.ResolvedModelDefaultsList{Views: m.Snapshot.Records}}
		} else if m.Saved != nil {
			out.Change = &v1.WatchModelDefaultsResponse_Saved{Saved: *m.Saved}
		} else {
			out.Change = &v1.WatchModelDefaultsResponse_RemovedId{RemovedId: m.RemovedKey}
		}
		return transport.Send(ctx, func() error { return stream.Send(out) })
	})
	switch {
	case errors.Is(err, watch.ErrWatchUnauthorized):
		return connect.NewError(connect.CodeUnauthenticated, err)
	case errors.Is(err, store.ErrFeedUnavailable), errors.Is(err, watch.ErrAuthorizationUnavailable):
		return connect.NewError(connect.CodeUnavailable, err)
	case errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, err)
	}
	return publicError(err)
}
