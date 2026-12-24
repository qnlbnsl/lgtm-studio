package testruns

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// watchLimit is the number of runs of the first message of WatchTestRuns.
const watchLimit = 50

var errWatchStopping = errors.New("The server is stopping.")

// WatchTestRuns sends the newest 50 runs of a repository, or of one of its projects, then each
// committed change. A run of another project reads as removed.
func (p *Part) WatchTestRuns(ctx context.Context, req *connect.Request[lgtmv1.WatchTestRunsRequest], stream *connect.ServerStream[lgtmv1.WatchTestRunsResponse]) error {
	if !validPlace(req.Msg.GetRepositoryId(), req.Msg.GetProjectId()) || req.Msg.ProjectId != nil && !lowerUUID.MatchString(req.Msg.GetProjectId()) {
		return connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	var repositoryID string
	if err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) (err error) {
		repositoryID, err = placeOf(ctx, tx, req.Msg.GetRepositoryId(), req.Msg.GetProjectId())
		return err
	}); err != nil {
		return publicError(err)
	}
	filter := runFilter{repositoryID: repositoryID, projectID: req.Msg.ProjectId, limit: watchLimit}
	source := watch.Source[*lgtmv1.TestRun]{
		Topic: runsTopic,
		Scope: repositoryID,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.TestRun, error) {
			if err := checkRepository(ctx, tx, repositoryID); err != nil {
				return nil, err
			}
			return readRuns(ctx, tx, filter)
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*lgtmv1.TestRun, bool, error) {
			one := filter
			one.runID, one.limit = id, 1
			runs, err := readRuns(ctx, tx, one)
			if err != nil || len(runs) == 0 {
				return nil, false, err
			}
			return runs[0], true, nil
		},
	}
	return serveWatch(ctx, p, source, func(message watch.Message[*lgtmv1.TestRun]) error {
		response := &lgtmv1.WatchTestRunsResponse{Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &lgtmv1.WatchTestRunsResponse_All{All: &lgtmv1.TestRunList{Runs: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &lgtmv1.WatchTestRunsResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &lgtmv1.WatchTestRunsResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		return stream.Send(response)
	})
}

// WatchTestBell sends the entries of the bell of tests, then each change: every open proposal
// (rule 62), and every failed run that the owner started until a later run of the owner passes
// (rule 63).
func (p *Part) WatchTestBell(ctx context.Context, _ *connect.Request[lgtmv1.WatchTestBellRequest], stream *connect.ServerStream[lgtmv1.WatchTestBellResponse]) error {
	source := watch.Source[*lgtmv1.TestBellEntry]{
		Topic: bellTopic,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.TestBellEntry, error) {
			return readBell(ctx, tx, "")
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*lgtmv1.TestBellEntry, bool, error) {
			entries, err := readBell(ctx, tx, id)
			if err != nil || len(entries) == 0 {
				return nil, false, err
			}
			return entries[0], true, nil
		},
	}
	return serveWatch(ctx, p, source, func(message watch.Message[*lgtmv1.TestBellEntry]) error {
		response := &lgtmv1.WatchTestBellResponse{Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &lgtmv1.WatchTestBellResponse_All{All: &lgtmv1.TestBellEntryList{Entries: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &lgtmv1.WatchTestBellResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &lgtmv1.WatchTestBellResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		return stream.Send(response)
	})
}

// readBell reads the entries of the bell, or the one entry of a proposal or run.
func readBell(ctx context.Context, q machines.Querier, id string) ([]*lgtmv1.TestBellEntry, error) {
	entries := []*lgtmv1.TestBellEntry{}
	// The website reaches the tests of a project without a repository by the project.
	const project = `coalesce((SELECT p.id FROM projects p JOIN repositories r ON r.id = p.repository_id WHERE r.id = t.repository_id AND r.scratch LIMIT 1), '')`
	rows, err := q.Query(ctx, `
SELECT id, repository_id, `+project+` FROM test_proposals t WHERE decision IS NULL AND ($1 = '' OR id = $1) ORDER BY seen_at, id`, id)
	if err != nil {
		return nil, err
	}
	type owned struct{ ID, RepositoryID, ProjectID string }
	var proposals []owned
	for rows.Next() {
		var row owned
		if err := rows.Scan(&row.ID, &row.RepositoryID, &row.ProjectID); err != nil {
			rows.Close()
			return nil, err
		}
		proposals = append(proposals, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, row := range proposals {
		found, err := readProposals(ctx, q, row.RepositoryID, row.ID)
		if err != nil {
			return nil, err
		}
		for _, proposal := range found {
			entries = append(entries, &lgtmv1.TestBellEntry{RepositoryId: row.RepositoryID, ProjectId: row.ProjectID,
				Entry: &lgtmv1.TestBellEntry_Proposal{Proposal: proposal}})
		}
	}
	runIDs, err := collectStrings(ctx, q, `
SELECT id FROM test_runs WHERE bell AND finished_at > clock_timestamp() - interval '24 hours' AND ($1 = '' OR id = $1)
ORDER BY finished_at, id`, id)
	if err != nil {
		return nil, err
	}
	for _, runID := range runIDs {
		runs, err := readRuns(ctx, q, runFilter{runID: runID, limit: 1})
		if err != nil {
			return nil, err
		}
		for _, run := range runs {
			entries = append(entries, &lgtmv1.TestBellEntry{RepositoryId: run.GetRepositoryId(), ProjectId: run.GetProjectId(),
				Entry: &lgtmv1.TestBellEntry_FailedRun{FailedRun: run}})
		}
	}
	return entries, nil
}

// serveWatch serves a watch of an owner session until the session, the runner or the server ends.
func serveWatch[T any](ctx context.Context, p *Part, source watch.Source[T], send func(watch.Message[T]) error) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)

	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return watchError(watch.ErrWatchUnauthorized, false)
	}
	if p.shutdown != nil {
		if p.shutdown.Err() != nil {
			return watchError(errWatchStopping, false)
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(p.shutdown, func() { cancel(errWatchStopping) })
		defer stop()
	}
	if p.follower == nil || p.sessions == nil {
		return watchError(store.ErrFeedUnavailable, false)
	}
	source.Authorize = func(ctx context.Context, tx *store.ReadTx) error {
		err := p.sessions.CheckInRead(ctx, tx, verifier)
		if errors.Is(err, auth.ErrNoSession) {
			return watch.ErrWatchUnauthorized
		}
		return err
	}
	sentSnapshot := false
	err := watch.Serve(ctx, p.store, p.follower, source, func(ctx context.Context, message watch.Message[T]) error {
		err := transport.Send(ctx, func() error { return send(message) })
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
