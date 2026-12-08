package harnesssettings

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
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
	if s.options.Follower == nil || s.options.Sessions == nil {
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	}
	if s.options.Shutdown != nil {
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.options.Shutdown, func() {
			cancel(connect.NewError(connect.CodeUnavailable, errors.New("The server is stopping.")))
		})
		defer stop()
	}
	source := watch.Source[T]{
		Topic: topic,
		Scope: scope,
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.options.Sessions.CheckInRead(ctx, tx, verifier)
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
	err := watch.Serve(ctx, s.options.Store, s.options.Follower, source, send)
	switch {
	case errors.Is(err, errInstallEnded):
		return nil
	case errors.Is(err, watch.ErrWatchUnauthorized):
		return connect.NewError(connect.CodeUnauthenticated, err)
	case errors.Is(err, watch.ErrAuthorizationUnavailable), errors.Is(err, store.ErrFeedUnavailable):
		return connect.NewError(connect.CodeUnavailable, err)
	case errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, err)
	default:
		return changeError(err)
	}
}

func (s *Service) WatchHarnessSettings(ctx context.Context, _ *connect.Request[webv1.WatchHarnessSettingsRequest], stream *connect.ServerStream[webv1.WatchHarnessSettingsResponse]) error {
	return serveWatch(ctx, s, settingsTopic, "", func(ctx context.Context, tx *store.ReadTx) (*webv1.HarnessSettings, error) {
		settings, err := readSettings(ctx, tx)
		if err != nil {
			return nil, err
		}
		return settings, showSupport(ctx, tx, settings)
	}, func(ctx context.Context, msg watch.Message[*webv1.HarnessSettings]) error {
		response := &webv1.WatchHarnessSettingsResponse{Position: &webv1.FeedPosition{Value: uint64(msg.Position)}}
		if msg.Snapshot != nil {
			response.Change = &webv1.WatchHarnessSettingsResponse_All{All: &webv1.HarnessSettingsList{Settings: msg.Snapshot.Records}}
		} else if msg.Saved != nil {
			response.Change = &webv1.WatchHarnessSettingsResponse_Saved{Saved: *msg.Saved}
		} else {
			return nil
		}
		return transport.Send(ctx, func() error { return stream.Send(response) })
	})
}

func (s *Service) WatchModels(ctx context.Context, req *connect.Request[webv1.WatchModelsRequest], stream *connect.ServerStream[webv1.WatchModelsResponse]) error {
	if s.options.ModelPolicy != nil {
		return s.options.ModelPolicy.WatchModels(ctx, req, stream)
	}
	project, err := projectID(req.Msg.ProjectId)
	if err != nil {
		return err
	}
	var revision uint64
	return serveWatch(ctx, s, selection.ModelsTopic, "", func(ctx context.Context, tx *store.ReadTx) (*webv1.ModelTable, error) {
		return selection.ModelTable(ctx, tx, project)
	}, func(ctx context.Context, msg watch.Message[*webv1.ModelTable]) error {
		response := &webv1.WatchModelsResponse{Position: &webv1.FeedPosition{Value: uint64(msg.Position)}}
		switch {
		case msg.Snapshot != nil:
			response.Change = &webv1.WatchModelsResponse_All{All: &webv1.ModelTableList{Tables: msg.Snapshot.Records}}
			revision = msg.Snapshot.Records[0].GetRevision()
		case msg.Saved != nil && (*msg.Saved).GetRevision() != revision:
			response.Change = &webv1.WatchModelsResponse_Saved{Saved: *msg.Saved}
			revision = (*msg.Saved).GetRevision()
		default:
			return nil
		}
		return transport.Send(ctx, func() error { return stream.Send(response) })
	})
}
