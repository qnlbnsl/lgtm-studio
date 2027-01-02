// Package mockups keeps recorded designs and presents them on the website.
package mockups

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const (
	mockTopic      = "mockups"
	designTopic    = "design_files"
	approvalNotice = "The owner approved the design."
)

var (
	errInvalid      = store.NewDomainError("The request is not valid.")
	errNotFound     = store.NewDomainError("The project, repository or mockup was not found.")
	errNoCheckout   = store.NewDomainError("The checkout of the design was not found.")
	errNoAgent      = store.NewDomainError("No agent can receive the message.")
	errMissingPath  = store.NewDomainError("A path of the mockups is not in the commit.")
	errMachineReply = store.NewDomainError("The machine could not read the design.")
	errChanged      = store.NewDomainError("The mockups changed during the request.")
	errStopping     = store.NewDomainError("The server is stopping.")
	errStale        = store.NewDomainError("The mockups changed since the page showed them.")
	errNoDesign     = store.NewDomainError("The mockups name no design file.")
	errDesignUnread = store.NewDomainError("The machine did not say whether the design file exists. Try again.")
	// errUnknownComment refuses a reply under a comment that the caller's project does not hold.
	errUnknownComment = store.NewDomainError("The comment of the mockups was not found.")
)

type Machines interface {
	Call(context.Context, string, machinecalls.Request) (machinecalls.Result, error)
}

type Options struct {
	Store            *store.Store
	UINotice         func(context.Context, *store.Tx, string, string, string) error
	Sessions         *auth.Sessions
	Follower         *store.Follower
	Shutdown         context.Context
	Display          *display.Listener
	Agents           *agents.Service
	Machines         Machines
	Held             func(context.Context, *store.Tx, string) (bool, error)
	EditorURL        string
	EditorToolsURL   string
	EditorTransport  http.RoundTripper
	ReviewBrowserURL string
	ImportPage       func(id, launch, agent, start string) http.Handler
}

type Service struct {
	RemindImportReviewer func(context.Context, *store.Tx, string, string, string, string) error
	StartImportReviewer  func(context.Context, *store.Tx, string, agents.WorkerStart) (agents.StartedWorker, error)
	assignments          sync.Map // project and operation to completion channel
	joins                sync.Map // join ID to *designJoin
	previewLoads         previewFailures
	sweepKey             string
	options              Options
	importGit            settings.GitReader
	uiStep               sync.Mutex // Guards uiTurns.
	uiTurns              map[string]*uiTurn
	uiMu                 sync.Mutex
	drawing              []*drawingCall
	lastDrawing          []drawingCall
	uiQueues             map[uiFile]*uiQueue
	browserSlots         chan struct{}
	editorSlots          chan struct{}
	lastFonts            fontReport
	saved                savedFiles
}

// SetImportGit supplies the same commit identity as other Studio Git operations.
func (s *Service) SetImportGit(read settings.GitReader) { s.importGit = read }

func New(options Options) *Service {
	return &Service{
		sweepKey: rand.Text(), options: options, uiTurns: make(map[string]*uiTurn), browserSlots: make(chan struct{}, 12),
		// The pinned adapter accepts two requests. Only drawing jobs may
		// use both, even when reads and font checks arrive together.
		editorSlots: make(chan struct{}, 1),
	}
}

func validID(id string) bool {
	return id != "" && len(id) <= 128 && utf8.ValidString(id) && !strings.ContainsRune(id, 0)
}

func newTarget(project, repository string) (target, error) {
	if (project == "") == (repository == "") || !validID(project+repository) {
		return target{}, errInvalid
	}
	return target{projectID: project, repositoryID: repository}, nil
}

func publicError(err error) error {
	var ce *connect.Error
	var preview *previewProblem
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ce):
		return ce
	case errors.Is(err, errInvalid), errors.Is(err, errRecordSize), errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, errNotFound), errors.Is(err, pgx.ErrNoRows):
		return connect.NewError(connect.CodeNotFound, store.NewDomainError("The project, repository or mockup was not found."))
	case errors.As(err, &preview):
		if preview.outside {
			return connect.NewError(connect.CodeInvalidArgument, errInvalid)
		}
		return connect.NewError(connect.CodeFailedPrecondition, errMissingPath)
	case errors.Is(err, errNoCheckout), errors.Is(err, errNoAgent), errors.Is(err, errMissingPath), errors.Is(err, errNoDesign),
		errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, errChanged), errors.Is(err, errStale), errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, err)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, watch.ErrWatchUnauthorized):
		return connect.NewError(connect.CodeUnauthenticated, err)
	case errors.Is(err, errMachineReply), errors.Is(err, errDesignUnread), errors.Is(err, errAgentOffline), errors.Is(err, errStopping), errors.Is(err, watch.ErrAuthorizationUnavailable),
		errors.Is(err, store.ErrFeedUnavailable):
		return connect.NewError(connect.CodeUnavailable, err)
	default:
		return publicerr.OrUnreachable(err)
	}
}

func (s *Service) call(ctx context.Context, p place, req machinecalls.Request) (machinecalls.Result, error) {
	if s.options.Machines == nil {
		return machinecalls.Result{}, machinecalls.NotConnected()
	}
	if p.checkout == "" {
		return machinecalls.Result{}, errNoCheckout
	}
	req.Call.CheckoutPath = p.checkout
	return s.options.Machines.Call(ctx, p.machine, req)
}

func (s *Service) write(ctx context.Context, header http.Header, procedure string, req proto.Message,
	apply func(context.Context, *store.Tx) error) error {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return publicError(watch.ErrWatchUnauthorized)
	}
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return publicError(store.ErrInvalidRequestKey)
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return publicError(errInvalid)
	}
	fingerprint := binary.BigEndian.AppendUint64(nil, uint64(len(procedure)))
	fingerprint = append(fingerprint, procedure...)
	fingerprint = append(fingerprint, encoded...)
	const version = 1
	_, err = s.options.Store.WriteOnce(ctx, store.Request{
		Key: keys[0], Caller: "owner", Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := apply(ctx, tx); err != nil {
			return nil, err
		}
		return []byte{}, nil
	})
	return publicError(err)
}

func serveWatch[T any](ctx context.Context, s *Service, topic, key string, read func(context.Context, *store.ReadTx) (T, error),
	send func(context.Context, watch.Message[T]) error) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	verifier, ok := api.SessionVerifier(ctx)
	if !ok || s.options.Sessions == nil {
		return publicError(watch.ErrWatchUnauthorized)
	}
	if s.options.Shutdown != nil {
		ctxWithEnd, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.options.Shutdown, func() { cancel(errStopping) })
		defer stop()
		ctx = ctxWithEnd
	}
	if s.options.Follower == nil {
		return publicError(store.ErrFeedUnavailable)
	}
	source := watch.Source[T]{
		Topic: topic, Scope: key,
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.options.Sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]T, error) {
			current, err := read(ctx, tx)
			if err != nil {
				return nil, err
			}
			return []T{current}, nil
		},
		Load: func(ctx context.Context, tx *store.ReadTx, _ string) (T, bool, error) {
			current, err := read(ctx, tx)
			return current, err == nil, err
		},
	}
	return publicError(watch.Serve(ctx, s.options.Store, s.options.Follower, source, send))
}

func (s *Service) WatchMockups(ctx context.Context, req *connect.Request[webv1.WatchMockupsRequest], stream *connect.ServerStream[webv1.WatchMockupsResponse]) error {
	t, err := newTarget(req.Msg.GetProjectId(), req.Msg.GetRepositoryId())
	if err != nil {
		return publicError(err)
	}
	return serveWatch(ctx, s, mockTopic, t.key(), func(ctx context.Context, tx *store.ReadTx) (*webv1.MockupState, error) {
		return readMocks(ctx, tx, t)
	}, func(ctx context.Context, message watch.Message[*webv1.MockupState]) error {
		reply := &webv1.WatchMockupsResponse{Position: &webv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			reply.Change = &webv1.WatchMockupsResponse_All{All: &webv1.MockupStateList{States: message.Snapshot.Records}}
		case message.Saved != nil:
			reply.Change = &webv1.WatchMockupsResponse_Saved{Saved: *message.Saved}
		default:
			reply.Change = &webv1.WatchMockupsResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		return transport.Send(ctx, func() error { return stream.Send(reply) })
	})
}

func (s *Service) ApproveScreen(ctx context.Context, req *connect.Request[webv1.ApproveScreenRequest]) (*connect.Response[webv1.ApproveScreenResponse], error) {
	project, id, rev := req.Msg.GetProjectId(), req.Msg.GetScreenId(), req.Msg.GetRev()
	if !validID(project) || !screenID.MatchString(id) || rev == 0 {
		return nil, publicError(errInvalid)
	}
	err := s.write(ctx, req.Header(), lgtmv1connect.MockupServiceApproveScreenProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		return approveScreen(ctx, tx, target{projectID: project}, id, rev)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.ApproveScreenResponse{}), nil
}

func (s *Service) ApproveDesign(ctx context.Context, req *connect.Request[webv1.ApproveDesignRequest]) (*connect.Response[webv1.ApproveDesignResponse], error) {
	project, revision := req.Msg.GetProjectId(), req.Msg.GetRevision()
	if !validID(project) || revision == 0 {
		return nil, publicError(errInvalid)
	}
	err := s.write(ctx, req.Header(), lgtmv1connect.MockupServiceApproveDesignProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		lead, err := projectLead(ctx, tx, project)
		if err != nil {
			return err
		}
		if _, err := s.options.Held(ctx, tx, lead.machine); err != nil {
			return err
		}
		t, err := resolveTarget(ctx, tx, target{projectID: project}, true)
		if err != nil {
			return err
		}
		if current, err := projectLead(ctx, tx, project); err != nil || current != lead {
			if err != nil {
				return err
			}
			return errChanged
		}
		m, err := designToApprove(ctx, tx, t, revision)
		if err != nil || m.approved != nil {
			return err
		}
		if err := approveMocks(ctx, tx, t, m.number); err != nil {
			return err
		}
		message, err := moveToPlan(ctx, tx, project)
		if err != nil {
			return err
		}
		if err := s.options.Agents.SendNotice(ctx, tx, lead.machine, lead.agent, lead.agent, message); err != nil {
			return err
		}
		return publishMocks(tx, t)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.ApproveDesignResponse{}), nil
}

// designToApprove returns the newest mockups of a project when they are the revision that the owner saw.
func designToApprove(ctx context.Context, q querier, t target, revision uint32) (mockRevision, error) {
	m, err := selectMock(ctx, q, t.key(), "", 0)
	if errors.Is(err, pgx.ErrNoRows) {
		return mockRevision{}, errNotFound
	}
	if err == nil && m.number != revision {
		return mockRevision{}, errStale
	}
	return m, err
}

// moveToPlan follows a kept workflow's owner move to a project phase named Plan.
func moveToPlan(ctx context.Context, tx *store.Tx, project string) (string, error) {
	var from string
	var hash []byte
	var agreed bool
	err := tx.QueryRow(ctx, `
SELECT phase_id, workflow_sha256, end_result_agreed FROM project_stages WHERE project_id = $1`, project).Scan(&from, &hash, &agreed)
	if errors.Is(err, pgx.ErrNoRows) {
		return approvalNotice, nil
	}
	if err != nil {
		return "", err
	}
	kept, err := workflow.Kept(ctx, tx, hash)
	if err != nil {
		return "", err
	}
	plan := workflow.Phase(kept, "plan")
	if plan.GetScope() != webv1.PhaseScope_PHASE_SCOPE_PROJECT || from == plan.GetId() {
		return approvalNotice, nil
	}
	for _, move := range workflow.Moves(kept, from, plan.GetId()) {
		met, _ := workflow.Evaluate(move.GetGate(), workflow.Facts{EndResultAgreed: agreed})
		if move.GetBy() != webv1.MoveActor_MOVE_ACTOR_OWNER || !met {
			continue
		}
		if _, err := tx.Exec(ctx, `
UPDATE project_stages SET phase_id = $2, phase_entered_at = transaction_timestamp() WHERE project_id = $1`, project, plan.GetId()); err != nil {
			return "", err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: "project_stages", Scope: project, Key: project, Change: store.Saved}); err != nil {
			return "", err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: "every_project_stage", Key: project, Change: store.Saved}); err != nil {
			return "", err
		}
		return workflow.StepsMessage(kept, plan.GetId(), approvalNotice), nil
	}
	return approvalNotice, nil
}

func (s *Service) MarkMockChangesSeen(ctx context.Context, req *connect.Request[webv1.MarkMockChangesSeenRequest]) (*connect.Response[webv1.MarkMockChangesSeenResponse], error) {
	if !validID(req.Msg.GetProjectId()) {
		return nil, publicError(errInvalid)
	}
	for _, id := range req.Msg.GetChangeIds() {
		if !validID(id) {
			return nil, publicError(errInvalid)
		}
	}
	err := s.write(ctx, req.Header(), lgtmv1connect.MockupServiceMarkMockChangesSeenProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		t, err := resolveTarget(ctx, tx, target{projectID: req.Msg.GetProjectId()}, true)
		if err != nil {
			return err
		}
		result, err := tx.Exec(ctx, "UPDATE mockup_changes SET seen = true WHERE scope = $1 AND id = ANY($2) AND NOT seen",
			t.key(), req.Msg.GetChangeIds())
		if err != nil || result.RowsAffected() == 0 {
			return err
		}
		return publishMocks(tx, t)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.MarkMockChangesSeenResponse{}), nil
}

func feedbackTarget(ctx context.Context, q querier, project, screen string) (place, string, error) {
	if screen == "" {
		lead, err := projectLead(ctx, q, project)
		return lead, "the design", err
	}
	key := target{projectID: project}.key()
	m, err := selectMock(ctx, q, key, "", 0)
	if errors.Is(err, pgx.ErrNoRows) {
		return place{}, "", errNotFound
	}
	if err != nil {
		return place{}, "", err
	}
	screens, err := selectScreens(ctx, q, key, m.number)
	if err != nil {
		return place{}, "", err
	}
	if state := screens[screen]; state != nil {
		for _, info := range m.record.Screens {
			if info.Id == screen {
				p, err := agentPlace(ctx, q, state.agent)
				return p, info.Name, err
			}
		}
	}
	return place{}, "", errNotFound
}

func (s *Service) SendMockFeedback(ctx context.Context, req *connect.Request[webv1.SendMockFeedbackRequest]) (*connect.Response[webv1.SendMockFeedbackResponse], error) {
	project, screen, message := req.Msg.GetProjectId(), req.Msg.GetScreenId(), req.Msg.GetText()
	if !validID(project) || (req.Msg.ScreenId != nil && !screenID.MatchString(screen)) ||
		len(message) > 4096 || strings.TrimSpace(message) == "" || strings.ContainsRune(message, 0) {
		return nil, publicError(errInvalid)
	}
	err := s.write(ctx, req.Header(), lgtmv1connect.MockupServiceSendMockFeedbackProcedure, req.Msg, func(ctx context.Context, tx *store.Tx) error {
		p, _, err := feedbackTarget(ctx, tx, project, screen)
		if err != nil {
			return err
		}
		if _, err := s.options.Held(ctx, tx, p.machine); err != nil {
			return err
		}
		t, err := resolveTarget(ctx, tx, target{projectID: project}, true)
		if err != nil {
			return err
		}
		current, name, err := feedbackTarget(ctx, tx, project, screen)
		if err != nil {
			return err
		}
		if current != p {
			return errChanged
		}
		var comment int64
		if err := tx.QueryRow(ctx, "INSERT INTO mockup_comments (scope, screen_id, text) VALUES ($1, $2, $3) RETURNING id",
			t.key(), screen, message).Scan(&comment); err != nil {
			return err
		}
		if _, err := s.options.Agents.WakeAgent(ctx, tx, p.machine, p.agent, "", "", feedbackMessage(name, comment, message)); err != nil {
			return err
		}
		return publishMocks(tx, t)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.SendMockFeedbackResponse{}), nil
}

// feedbackMessage is the owner's feedback as the agent receives it. It names the comment that keeps
// the feedback, so that the agent can answer under it with reply_on_mockup (decided 2026-12-02).
func feedbackMessage(name string, comment int64, text string) string {
	return "Feedback on " + name + " (comment " + strconv.FormatInt(comment, 10) + "): " + text
}
