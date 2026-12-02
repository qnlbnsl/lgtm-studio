package reviews

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// Service answers the three review calls of WorkService: WatchReviews, DecideStatement and
// ApproveReviewRound. The API mounts it beside the Board's service.
type Service struct {
	reviews  *Reviews
	sessions *auth.Sessions
	follower *store.Follower
	shutdown context.Context
}

// NewService returns the review calls over the Reviews part. The watches end when shutdown ends.
func NewService(reviews *Reviews, sessions *auth.Sessions, follower *store.Follower, shutdown context.Context) *Service {
	return &Service{reviews: reviews, sessions: sessions, follower: follower, shutdown: shutdown}
}

func publicError(code connect.Code, sentence string) error {
	return connect.NewError(code, errors.New(sentence))
}

var (
	errSignIn      = publicError(connect.CodeUnauthenticated, "Sign in to continue.")
	errInvalidID   = publicError(connect.CodeInvalidArgument, "The identifier is not valid.")
	errServerStops = errors.New("The server is stopping.")
)

// WatchReviews sends every review series of a project, with its rounds, findings, scores, stuck
// statements and the owner's decisions, then each change.
func (s *Service) WatchReviews(ctx context.Context, req *connect.Request[webv1.WatchReviewsRequest], stream *connect.ServerStream[webv1.WatchReviewsResponse]) error {
	projectID := req.Msg.GetProjectId()
	if !validID(projectID) {
		return errInvalidID
	}
	source := watch.Source[*webv1.ReviewSeries]{
		Topic: topicReviews, Scope: projectID,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*webv1.ReviewSeries, error) {
			return listSeries(ctx, tx, projectID)
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*webv1.ReviewSeries, bool, error) {
			return loadSeries(ctx, tx, id)
		},
	}
	return s.serveWatch(ctx, source, func(m watch.Message[*webv1.ReviewSeries]) error {
		response := &webv1.WatchReviewsResponse{Position: &webv1.FeedPosition{Value: uint64(m.Position)}}
		switch {
		case m.Snapshot != nil:
			response.Change = &webv1.WatchReviewsResponse_All{All: &webv1.ReviewSeriesList{Series: m.Snapshot.Records}}
		case m.Saved != nil:
			response.Change = &webv1.WatchReviewsResponse_Saved{Saved: *m.Saved}
		default:
			response.Change = &webv1.WatchReviewsResponse_RemovedId{RemovedId: m.RemovedKey}
		}
		return stream.Send(response)
	})
}

// DecideStatement keeps, changes or drops a stuck statement of a series. The lead receives the
// decision, and the statement's count starts again.
func (s *Service) DecideStatement(ctx context.Context, req *connect.Request[webv1.DecideStatementRequest]) (*connect.Response[webv1.DecideStatementResponse], error) {
	if !validID(req.Msg.GetSeriesId()) {
		return nil, errInvalidID
	}
	if err := checkDecision(req.Msg); err != nil {
		return nil, publicError(connect.CodeInvalidArgument, err.Error())
	}
	id, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceDecideStatementProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) (string, error) { return s.reviews.decide(ctx, tx, req.Msg) })
	if err != nil {
		return nil, err
	}
	record, err := s.read(ctx, id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.DecideStatementResponse{Series: record}), nil
}

// ApproveReviewRound approves the round that waits for the owner, or ends the series as accepted.
func (s *Service) ApproveReviewRound(ctx context.Context, req *connect.Request[webv1.ApproveReviewRoundRequest]) (*connect.Response[webv1.ApproveReviewRoundResponse], error) {
	if !validID(req.Msg.GetSeriesId()) {
		return nil, errInvalidID
	}
	if !validText(req.Msg.GetNote(), maxNoteBytes) {
		return nil, publicError(connect.CodeInvalidArgument, "The note must be text of at most 1,024 bytes.")
	}
	id, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceApproveReviewRoundProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) (string, error) { return s.reviews.approve(ctx, tx, req.Msg) })
	if err != nil {
		return nil, err
	}
	record, err := s.read(ctx, id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.ApproveReviewRoundResponse{Series: record}), nil
}

func (s *Service) read(ctx context.Context, id string) (*webv1.ReviewSeries, error) {
	var record *webv1.ReviewSeries
	var found bool
	err := s.reviews.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		record, found, err = loadSeries(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, writeError(err)
	}
	if !found {
		return nil, publicError(connect.CodeNotFound, "The review series was not found.")
	}
	return record, nil
}

// ownerWrite runs one of the owner's changes in a keyed write, as the Board's calls of the owner
// do, and returns the identifier of the changed series. A retry with the same key and request
// changes nothing and returns the same identifier.
func (s *Service) ownerWrite(ctx context.Context, header http.Header, procedure string, req proto.Message,
	apply func(context.Context, *store.Tx) (string, error),
) (string, error) {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return "", errSignIn
	}
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	fingerprint, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return "", publicError(connect.CodeInvalidArgument, "The request is not valid.")
	}
	const version = 1
	receipt := store.Request{
		Key: keys[0], Caller: "owner", Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
	var own *ownerError
	reply, err := s.reviews.db.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		id, err := apply(ctx, tx)
		var refusal ownerError
		if errors.As(err, &refusal) {
			own = &refusal
		}
		if err != nil {
			return nil, err
		}
		return []byte(id), nil
	})
	// The store removes a foreign error's details, so the part's own refusal is kept.
	if own != nil {
		return "", publicError(own.code, own.sentence)
	}
	if err != nil {
		return "", writeError(err)
	}
	return string(reply), nil
}

func writeError(err error) error {
	switch {
	case errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, store.ErrRequestKeyConflict)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, store.ErrRequestFingerprintUnavailable)
	case errors.Is(err, machines.ErrNoMachine):
		return publicError(connect.CodeNotFound, "The machine was not found.")
	case errors.Is(err, context.Canceled):
		return publicError(connect.CodeCanceled, "The request was canceled.")
	case errors.Is(err, context.DeadlineExceeded):
		return publicError(connect.CodeDeadlineExceeded, "The request timed out.")
	}
	var dbErr *store.Error
	if errors.As(err, &dbErr) {
		if dbErr.Outcome() == store.OutcomeUnknown {
			return publicError(connect.CodeUnavailable, "The database did not confirm whether the write committed.")
		}
		if dbErr.Retryable() {
			return publicError(connect.CodeAborted, "The database was busy, retry the request.")
		}
	}
	return publicError(connect.CodeUnavailable, "The server cannot reach its database, try again.")
}

// serveWatch serves the watch of reviews under the rules of the other watches of the website.
func (s *Service) serveWatch(ctx context.Context, source watch.Source[*webv1.ReviewSeries], send func(watch.Message[*webv1.ReviewSeries]) error) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return errSignIn
	}
	if s.shutdown != nil {
		if s.shutdown.Err() != nil {
			return connect.NewError(connect.CodeUnavailable, errServerStops)
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.shutdown, func() { cancel(errServerStops) })
		defer stop()
	}
	if s.follower == nil {
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	}
	source.Authorize = func(ctx context.Context, tx *store.ReadTx) error {
		err := s.sessions.CheckInRead(ctx, tx, verifier)
		if errors.Is(err, auth.ErrNoSession) {
			return watch.ErrWatchUnauthorized
		}
		return err
	}
	sent := false
	err := watch.Serve(ctx, s.reviews.db, s.follower, source, func(ctx context.Context, m watch.Message[*webv1.ReviewSeries]) error {
		err := transport.Send(ctx, func() error { return send(m) })
		if err == nil && m.Snapshot != nil {
			sent = true
		}
		return err
	})
	return watchError(err, sent)
}

func watchError(err error, sentSnapshot bool) error {
	var dbErr *store.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, watch.ErrWatchUnauthorized):
		if !sentSnapshot {
			return errSignIn
		}
		return connect.NewError(connect.CodeUnauthenticated, watch.ErrWatchUnauthorized)
	case errors.Is(err, watch.ErrAuthorizationUnavailable):
		return connect.NewError(connect.CodeUnavailable, watch.ErrAuthorizationUnavailable)
	case errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, store.ErrWatchLagged)
	case errors.Is(err, store.ErrFeedUnavailable):
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	case errors.Is(err, errServerStops):
		return connect.NewError(connect.CodeUnavailable, errServerStops)
	case errors.Is(err, context.Canceled):
		return publicError(connect.CodeCanceled, "The request was canceled.")
	case errors.Is(err, context.DeadlineExceeded):
		return publicError(connect.CodeDeadlineExceeded, "The request timed out.")
	case errors.As(err, &dbErr) && dbErr.Retryable():
		return publicError(connect.CodeAborted, "The database was busy, retry the request.")
	default:
		return publicError(connect.CodeUnavailable, "The server cannot reach its database, try again.")
	}
}
