package board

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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// Service answers WorkService. The calls of later items answer "unimplemented" until they land.
type Service struct {
	lgtmv1connect.UnimplementedWorkServiceHandler
	board     *Board
	workflows *workflow.Service
	sessions  *auth.Sessions
	follower  *store.Follower
	shutdown  context.Context
}

// NewService returns WorkService over the Board and Workflow parts. The watches end when shutdown
// ends.
func NewService(board *Board, workflows *workflow.Service, sessions *auth.Sessions, follower *store.Follower, shutdown context.Context) *Service {
	return &Service{board: board, workflows: workflows, sessions: sessions, follower: follower, shutdown: shutdown}
}

// The codes of the owner's refusals.
const (
	codeInvalidArgument    = connect.CodeInvalidArgument
	codeNotFound           = connect.CodeNotFound
	codeFailedPrecondition = connect.CodeFailedPrecondition
)

// ownerError is a refusal of an owner's call, with its code and its one sentence.
type ownerError struct {
	code     connect.Code
	sentence string
}

func (e ownerError) Error() string { return e.sentence }

func publicError(code connect.Code, sentence string) error {
	return connect.NewError(code, errors.New(sentence))
}

var (
	errSignIn      = publicError(connect.CodeUnauthenticated, "Sign in to continue.")
	errInvalidID   = publicError(connect.CodeInvalidArgument, "The identifier is not valid.")
	errServerStops = errors.New("The server is stopping.")
)

// ownerWrite runs one of the owner's changes in a keyed write that holds the lock of the
// project's machine, and returns the identifier of the changed record. A retry with the same key
// and request changes nothing and returns the same identifier.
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
	reply, err := s.board.db.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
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
	// The store removes a foreign error's details, so the service's own refusal is kept.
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

// readRecord reads one record after a write.
func readRecord[T any](ctx context.Context, s *Service, id string, load func(context.Context, querier, string) (T, bool, error)) (T, error) {
	var record T
	var found bool
	err := s.board.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		record, found, err = load(ctx, tx, id)
		return err
	})
	if err == nil && !found {
		return record, publicError(connect.CodeNotFound, "The record was not found.")
	}
	if err != nil {
		return record, writeError(err)
	}
	return record, nil
}

// MoveSprint moves a sprint by any move of its workflow, and tells the lead. An unmet gate is
// refused with failed_precondition and the server's sentence, unless override_gate is set.
func (s *Service) MoveSprint(ctx context.Context, req *connect.Request[webv1.MoveSprintRequest]) (*connect.Response[webv1.MoveSprintResponse], error) {
	if !validID(req.Msg.GetSprintId()) {
		return nil, errInvalidID
	}
	if to := req.Msg.GetToPhaseId(); to == "" || len(to) > workflow.MaxIDBytes {
		return nil, publicError(connect.CodeInvalidArgument, "The phase is not valid.")
	}
	id, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceMoveSprintProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) (string, error) {
			return s.board.ownerMoveSprint(ctx, tx, req.Msg.GetSprintId(), req.Msg.GetToPhaseId(), req.Msg.GetOverrideGate())
		})
	if err != nil {
		return nil, err
	}
	sprint, err := readRecord(ctx, s, id, loadSprint)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.MoveSprintResponse{Sprint: sprint}), nil
}

// RankSprint orders a sprint's card within its lane.
func (s *Service) RankSprint(ctx context.Context, req *connect.Request[webv1.RankSprintRequest]) (*connect.Response[webv1.RankSprintResponse], error) {
	if !validID(req.Msg.GetSprintId()) || req.Msg.BeforeSprintId != nil && !validID(req.Msg.GetBeforeSprintId()) {
		return nil, errInvalidID
	}
	id, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceRankSprintProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) (string, error) {
			return s.board.ownerRankSprint(ctx, tx, req.Msg.GetSprintId(), req.Msg.BeforeSprintId)
		})
	if err != nil {
		return nil, err
	}
	sprint, err := readRecord(ctx, s, id, loadSprint)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.RankSprintResponse{Sprint: sprint}), nil
}

// AddTask adds a task of the owner to a sprint whose lane is not done, and tells the lead.
func (s *Service) AddTask(ctx context.Context, req *connect.Request[webv1.AddTaskRequest]) (*connect.Response[webv1.AddTaskResponse], error) {
	if !validID(req.Msg.GetSprintId()) {
		return nil, errInvalidID
	}
	if req.Msg.GetTask() == nil {
		return nil, publicError(connect.CodeInvalidArgument, "The task is missing.")
	}
	id, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServiceAddTaskProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) (string, error) {
			return s.board.ownerAddTask(ctx, tx, req.Msg.GetSprintId(), req.Msg.GetTask())
		})
	if err != nil {
		return nil, err
	}
	task, err := readRecord(ctx, s, id, loadTask)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.AddTaskResponse{Task: task}), nil
}

// GetWorkflow passes the call to the Workflow part.
func (s *Service) GetWorkflow(ctx context.Context, req *connect.Request[webv1.GetWorkflowRequest]) (*connect.Response[webv1.GetWorkflowResponse], error) {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return nil, errSignIn
	}
	return s.workflows.GetWorkflow(ctx, req)
}

// WatchSprints sends every sprint of a project, or of every project of a repository, then each
// change.
func (s *Service) WatchSprints(ctx context.Context, req *connect.Request[webv1.WatchSprintsRequest], stream *connect.ServerStream[webv1.WatchSprintsResponse]) error {
	source := watch.Source[*webv1.Sprint]{Load: loadSprintFrom}
	switch scope := req.Msg.GetScope().(type) {
	case *webv1.WatchSprintsRequest_ProjectId:
		source.Topic, source.Scope = topicSprints, scope.ProjectId
		source.Snapshot = func(ctx context.Context, tx *store.ReadTx) ([]*webv1.Sprint, error) {
			return listSprints(ctx, tx, "s.project_id = $1", scope.ProjectId)
		}
	case *webv1.WatchSprintsRequest_RepositoryId:
		source.Topic, source.Scope = topicRepositorySprints, scope.RepositoryId
		source.Snapshot = func(ctx context.Context, tx *store.ReadTx) ([]*webv1.Sprint, error) {
			return listSprints(ctx, tx, "s.repository_id = $1", scope.RepositoryId)
		}
	}
	if !validID(source.Scope) {
		return errInvalidID
	}
	return serveWatch(ctx, s, source, func(m watch.Message[*webv1.Sprint]) error {
		response := &webv1.WatchSprintsResponse{Position: &webv1.FeedPosition{Value: uint64(m.Position)}}
		switch {
		case m.Snapshot != nil:
			response.Change = &webv1.WatchSprintsResponse_All{All: &webv1.SprintList{Sprints: m.Snapshot.Records}}
		case m.Saved != nil:
			response.Change = &webv1.WatchSprintsResponse_Saved{Saved: *m.Saved}
		default:
			response.Change = &webv1.WatchSprintsResponse_RemovedId{RemovedId: m.RemovedKey}
		}
		return stream.Send(response)
	})
}

// WatchTasks sends every task of a project, then each change.
func (s *Service) WatchTasks(ctx context.Context, req *connect.Request[webv1.WatchTasksRequest], stream *connect.ServerStream[webv1.WatchTasksResponse]) error {
	projectID := req.Msg.GetProjectId()
	if !validID(projectID) {
		return errInvalidID
	}
	source := watch.Source[*webv1.Task]{
		Topic: topicTasks, Scope: projectID,
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*webv1.Task, error) {
			return listTasks(ctx, tx, "t.project_id = $1", projectID)
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*webv1.Task, bool, error) {
			return loadTask(ctx, tx, id)
		},
	}
	return serveWatch(ctx, s, source, func(m watch.Message[*webv1.Task]) error {
		response := &webv1.WatchTasksResponse{Position: &webv1.FeedPosition{Value: uint64(m.Position)}}
		switch {
		case m.Snapshot != nil:
			response.Change = &webv1.WatchTasksResponse_All{All: &webv1.TaskList{Tasks: m.Snapshot.Records}}
		case m.Saved != nil:
			response.Change = &webv1.WatchTasksResponse_Saved{Saved: *m.Saved}
		default:
			response.Change = &webv1.WatchTasksResponse_RemovedId{RemovedId: m.RemovedKey}
		}
		return stream.Send(response)
	})
}

func loadSprintFrom(ctx context.Context, tx *store.ReadTx, id string) (*webv1.Sprint, bool, error) {
	return loadSprint(ctx, tx, id)
}

// serveWatch serves a watch of the Board under the rules of the other watches of the website: the
// session is checked at the start and again while the stream lasts.
func serveWatch[T any](ctx context.Context, s *Service, source watch.Source[T], send func(watch.Message[T]) error) error {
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
	err := watch.Serve(ctx, s.board.db, s.follower, source, func(ctx context.Context, m watch.Message[T]) error {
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
