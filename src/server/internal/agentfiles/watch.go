package agentfiles

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

var errWatchStopping = errors.New("The server is stopping.")

// serveWatch serves one watch of the service: it checks the session, ends with the server, and
// sends each message that the store's feed gives.
func serveWatch[T any](ctx context.Context, s *Service, topic string, snapshot func(context.Context, *store.ReadTx) ([]T, error),
	load func(context.Context, *store.ReadTx, string) (T, bool, error), send func(context.Context, watch.Message[T]) error) error {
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
	source := watch.Source[T]{
		Topic: topic,
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: snapshot,
		Load:     load,
	}
	sentSnapshot := false
	err := watch.Serve(ctx, s.store, s.follower, source, func(ctx context.Context, message watch.Message[T]) error {
		err := send(ctx, message)
		if err == nil && message.Snapshot != nil {
			sentSnapshot = true
		}
		return err
	})
	return watchError(err, sentSnapshot)
}

// WatchLevel sends a whole level, then the level again after each committed change of any level
// or of the agents' starts, so that its count of changed agents stays current (rule 38e).
func (s *Service) WatchLevel(ctx context.Context, req *connect.Request[lgtmv1.WatchLevelRequest], stream *connect.ServerStream[lgtmv1.WatchLevelResponse]) error {
	ref, err := levelRef(req.Msg.ProjectId, req.Msg.RepositoryId)
	if err != nil {
		return err
	}
	read := func(ctx context.Context, tx *store.ReadTx) (*lgtmv1.Level, error) {
		if err := checkLevelOwner(ctx, tx, ref); err != nil {
			return nil, err
		}
		level, err := readLevel(ctx, tx, ref)
		if err != nil {
			return nil, err
		}
		changed, err := changedAgents(ctx, tx)
		if err != nil {
			return nil, err
		}
		level.ChangedAgents = uint32(len(changed))
		return level, nil
	}
	return serveWatch(ctx, s, topic,
		func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.Level, error) {
			level, err := read(ctx, tx)
			if err != nil {
				return nil, err
			}
			return []*lgtmv1.Level{level}, nil
		},
		func(ctx context.Context, tx *store.ReadTx, _ string) (*lgtmv1.Level, bool, error) {
			level, err := read(ctx, tx)
			return level, err == nil, err
		},
		func(ctx context.Context, message watch.Message[*lgtmv1.Level]) error {
			response := &lgtmv1.WatchLevelResponse{Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)}}
			switch {
			case message.Snapshot != nil:
				response.Change = &lgtmv1.WatchLevelResponse_All{All: &lgtmv1.LevelList{Levels: message.Snapshot.Records}}
			case message.Saved != nil:
				response.Change = &lgtmv1.WatchLevelResponse_Saved{Saved: *message.Saved}
			default:
				response.Change = &lgtmv1.WatchLevelResponse_RemovedId{RemovedId: ref.key()}
			}
			return transport.Send(ctx, func() error { return stream.Send(response) })
		})
}

// WatchToolSecrets sends the names of the secrets, never their values, then each change.
func (s *Service) WatchToolSecrets(ctx context.Context, _ *connect.Request[lgtmv1.WatchToolSecretsRequest], stream *connect.ServerStream[lgtmv1.WatchToolSecretsResponse]) error {
	return serveWatch(ctx, s, secretsTopic,
		func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.ToolSecret, error) {
			return readSecrets(ctx, tx, "")
		},
		func(ctx context.Context, tx *store.ReadTx, name string) (*lgtmv1.ToolSecret, bool, error) {
			secrets, err := readSecrets(ctx, tx, name)
			if err != nil || len(secrets) == 0 {
				return nil, false, err
			}
			return secrets[0], true, nil
		},
		func(ctx context.Context, message watch.Message[*lgtmv1.ToolSecret]) error {
			response := &lgtmv1.WatchToolSecretsResponse{Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)}}
			switch {
			case message.Snapshot != nil:
				response.Change = &lgtmv1.WatchToolSecretsResponse_All{All: &lgtmv1.ToolSecretList{Secrets: message.Snapshot.Records}}
			case message.Saved != nil:
				response.Change = &lgtmv1.WatchToolSecretsResponse_Saved{Saved: *message.Saved}
			default:
				response.Change = &lgtmv1.WatchToolSecretsResponse_RemovedId{RemovedId: message.RemovedKey}
			}
			return transport.Send(ctx, func() error { return stream.Send(response) })
		})
}

// WatchRoleTexts sends the text of every role, then each change.
func (s *Service) WatchRoleTexts(ctx context.Context, _ *connect.Request[lgtmv1.WatchRoleTextsRequest], stream *connect.ServerStream[lgtmv1.WatchRoleTextsResponse]) error {
	return serveWatch(ctx, s, roles.TextsTopic,
		func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.RoleText, error) {
			return roles.ReadTexts(ctx, tx, lgtmv1.AgentRole_AGENT_ROLE_UNSPECIFIED)
		},
		func(ctx context.Context, tx *store.ReadTx, key string) (*lgtmv1.RoleText, bool, error) {
			role, ok := lgtmv1.AgentRole_value[key]
			if !ok || role == 0 {
				return nil, false, nil
			}
			texts, err := roles.ReadTexts(ctx, tx, lgtmv1.AgentRole(role))
			if err != nil || len(texts) != 1 {
				return nil, false, err
			}
			return texts[0], true, nil
		},
		func(ctx context.Context, message watch.Message[*lgtmv1.RoleText]) error {
			response := &lgtmv1.WatchRoleTextsResponse{Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)}}
			switch {
			case message.Snapshot != nil:
				response.Change = &lgtmv1.WatchRoleTextsResponse_All{All: &lgtmv1.RoleTextList{Roles: message.Snapshot.Records}}
			case message.Saved != nil:
				response.Change = &lgtmv1.WatchRoleTextsResponse_Saved{Saved: *message.Saved}
			default:
				response.Change = &lgtmv1.WatchRoleTextsResponse_RemovedId{RemovedId: message.RemovedKey}
			}
			return transport.Send(ctx, func() error { return stream.Send(response) })
		})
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
