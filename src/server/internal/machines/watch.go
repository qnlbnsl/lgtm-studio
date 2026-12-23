package machines

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

var errServerStopping = errors.New("The server is stopping.")

type watchPresenceKey struct{}

// WatchingPresence reports whether a presence read serves a Machines watch.
func WatchingPresence(ctx context.Context) bool {
	watching, _ := ctx.Value(watchPresenceKey{}).(bool)
	return watching
}

// WatchRunners streams the machine snapshot and subsequent changes for a live session.
func (s *Service) WatchRunners(
	ctx context.Context,
	_ *connect.Request[lgtmv1.WatchRunnersRequest],
	stream *connect.ServerStream[lgtmv1.WatchRunnersResponse],
) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)

	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return watchError(watch.ErrWatchUnauthorized)
	}
	if s.watchShutdown != nil {
		if s.watchShutdown.Err() != nil {
			return watchError(errServerStopping)
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.watchShutdown, func() { cancel(errServerStopping) })
		defer stop()
	}

	follower := s.follower
	if follower == nil {
		// A service without the shared follower is a path for tests. It starts a follower for each watch,
		// and that follower reports its outages to the process log.
		var err error
		follower, err = store.StartFollower(ctx, s.store, reportOwnFollower)
		if err != nil {
			return watchError(err)
		}
		defer follower.Close()
	}

	source := watch.Source[*lgtmv1.Runner]{
		Topic: "machines",
		// A page reads the requests again when it receives the whole list.
		RefreshKey: machinesRefreshKey,
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.Runner, error) {
			machines, err := s.registry.List(ctx, tx)
			if err != nil {
				return nil, err
			}
			ids := make([]string, 0, len(machines))
			for _, machine := range machines {
				ids = append(ids, machine.ID)
			}
			rows, err := s.loadPresence(ctx, tx, ids)
			if err != nil {
				return nil, err
			}
			clients := make([]*lgtmv1.Runner, 0, len(machines))
			for _, machine := range machines {
				presence := rows[machine.ID]
				clients = append(clients, withRoles(machine, ProjectWithPresence(machine, &presence)))
			}
			return clients, nil
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*lgtmv1.Runner, bool, error) {
			machine, err := s.registry.Get(ctx, tx, id)
			if errors.Is(err, ErrNoMachine) {
				return nil, false, nil
			}
			if err != nil {
				return nil, false, err
			}
			client, err := s.projectOne(ctx, tx, machine)
			return client, err == nil, err
		},
	}
	ctx = context.WithValue(ctx, watchPresenceKey{}, true)
	err := watch.Serve(ctx, s.store, follower, source, func(ctx context.Context, message watch.Message[*lgtmv1.Runner]) error {
		return transport.Send(ctx, func() error {
			return stream.Send(watchResponse(message))
		})
	})
	return watchError(err)
}

// ownFollowerReport is the message of an outage of a watch's own follower in the process log.
const ownFollowerReport = "store_report"

// reportOwnFollower writes an outage of a watch's own follower to the process log.
func reportOwnFollower(err error) {
	slog.Warn(ownFollowerReport, "error", err.Error())
}

func watchResponse(message watch.Message[*lgtmv1.Runner]) *lgtmv1.WatchRunnersResponse {
	response := &lgtmv1.WatchRunnersResponse{
		Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)},
	}
	switch {
	case message.Snapshot != nil:
		response.Change = &lgtmv1.WatchRunnersResponse_All{All: &lgtmv1.RunnerList{Runners: message.Snapshot.Records}}
	case message.Saved != nil:
		response.Change = &lgtmv1.WatchRunnersResponse_Saved{Saved: *message.Saved}
	default:
		response.Change = &lgtmv1.WatchRunnersResponse_RemovedId{RemovedId: message.RemovedKey}
	}
	return response
}

func watchError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, watch.ErrWatchUnauthorized):
		return connect.NewError(connect.CodeUnauthenticated, watch.ErrWatchUnauthorized)
	case errors.Is(err, watch.ErrAuthorizationUnavailable):
		return connect.NewError(connect.CodeUnavailable, watch.ErrAuthorizationUnavailable)
	case errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, store.ErrWatchLagged)
	case errors.Is(err, store.ErrFeedUnavailable):
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	case errors.Is(err, errServerStopping):
		return connect.NewError(connect.CodeUnavailable, errServerStopping)
	default:
		return publicerr.OrUnreachable(err)
	}
}
