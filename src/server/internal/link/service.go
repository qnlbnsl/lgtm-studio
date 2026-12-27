// Package link answers the calls that a machine makes on the server.
package link

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
)

// Service handles machine joins and streams.
type Service struct {
	// The calls of stage 2 that no part answers yet reply with `unimplemented`.
	linkv1connect.UnimplementedLinkServiceHandler

	store        *store.Store
	tokens       *machines.Tokens
	serverKey    ed25519.PublicKey
	streaming    *streamingService
	commandSlots commandSlots
	// serveCalls runs the service stream of a machine. Nil answers Serve with `unimplemented`.
	serveCalls ServeFunc
	// readAttachment answers ReadAttachment. Nil answers it with `unimplemented`. Stage 2, part 8.
	readAttachment ReadAttachmentFunc
	getPushToken   GetPushTokenFunc
	browserTab     BrowserTabFunc
	authorizeTool  AuthorizeToolFunc
	agentStopping  AgentStoppingFunc
	backupKeys     SessionBackupKeys
	backupSlots    chan struct{}
}

type streamingService struct {
	life     context.Context
	registry *machines.Registry
	state    *State
	hub      *Hub
	key      ed25519.PrivateKey
	options  Options

	running        atomic.Bool
	cleanup        disconnectQueue
	cleanupRetry   time.Duration
	cleanupTimeout time.Duration
	feedRetry      time.Duration
	feedTimeout    time.Duration
}

// NewService creates the link service for one server.
func NewService(s *store.Store, t *machines.Tokens, serverKey ed25519.PublicKey) *Service {
	return &Service{backupSlots: make(chan struct{}, 4), store: s, tokens: t, serverKey: slices.Clone(serverKey)}
}

// ServeStream is the server's end of one service stream.
type ServeStream interface {
	Receive() (*linkv1.ServeRequest, error)
	Send(*linkv1.ServeResponse) error
}

// ServeFunc runs one service stream of an authenticated machine until it ends. Stage 2, part 9.
type ServeFunc func(ctx context.Context, machineID, streamID string, stream ServeStream) error

// SetServe installs the part that runs the service streams. It is called before the server serves.
func (s *Service) SetServe(serve ServeFunc) { s.serveCalls = serve }

// ReadAttachmentFunc answers the machine's ReadAttachment in the link's write, after the link
// checked that the request names a current start of the machine. The part decides whether a
// Prompt or Steer of that agent and start named the attachment. Stage 2, part 8.
type ReadAttachmentFunc func(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.ReadAttachmentRequest) (*linkv1.ReadAttachmentResponse, error)

// SetReadAttachment installs the part that answers ReadAttachment. It is called before the server
// serves.
func (s *Service) SetReadAttachment(read ReadAttachmentFunc) { s.readAttachment = read }

// GetPushTokenFunc resolves credentials for a folder on an authenticated machine.
type GetPushTokenFunc func(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.GetPushTokenRequest) (*linkv1.GetPushTokenResponse, error)

// SetGetPushToken installs the credential provider before the server serves.
func (s *Service) SetGetPushToken(get GetPushTokenFunc) { s.getPushToken = get }

// BrowserTabFunc receives a verified call after the machine lock has been released.
type BrowserTabFunc func(context.Context, *linkv1.CallToolRequest) *linkv1.CallToolResponse

// AgentStoppingFunc says whether a stop of this start of an agent was requested.
type AgentStoppingFunc func(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) (bool, error)

// AuthorizeToolFunc refuses a tool call that the caller's assignment does not allow.
type AuthorizeToolFunc func(ctx context.Context, tx *store.Tx, req *linkv1.CallToolRequest) (*linkv1.ToolRefusal, error)

func (s *Service) SetBrowserTab(call BrowserTabFunc, stopping AgentStoppingFunc, authorize AuthorizeToolFunc) {
	s.browserTab, s.agentStopping, s.authorizeTool = call, stopping, authorize
}

type callerRole uint8

const (
	agentCaller callerRole = iota + 1
	testCaller
	serviceCaller
)

// linkCaller authenticates a call beside the stream that is not unary: its token names the current
// connection of an approved machine with the required role.
func (s *Service) linkCaller(ctx context.Context, tokens []string, role callerRole) (*Handle, error) {
	if s.streaming == nil || len(tokens) != 1 || len(tokens[0]) != base64.RawURLEncoding.EncodedLen(sha256.Size) {
		return nil, connect.NewError(connect.CodeUnauthenticated, errUnauthenticatedLink)
	}
	hub, state := s.streaming.hub, s.streaming.state
	hash := sha256.Sum256([]byte(tokens[0]))
	handle := hub.connectionForToken(hash)
	if handle == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errUnauthenticatedLink)
	}
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		machine, err := state.registry.Get(ctx, tx, handle.machineID)
		if errors.Is(err, machines.ErrNoMachine) {
			return errUnauthenticatedLink
		}
		if err != nil {
			return err
		}
		var current bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM link_machines m JOIN link_connections c USING (machine_id)
               WHERE m.machine_id = $1 AND c.stream_id = $2)`, handle.machineID, handle.streamID).Scan(&current); err != nil {
			return err
		}
		if !current || machine.Approval != machines.ApprovalApproved || hub.connectionForToken(hash) != handle {
			return errUnauthenticatedLink
		}
		if !(role == agentCaller && machine.RunsAgents || role == testCaller && machine.RunsTests || role == serviceCaller && (machine.RunsAgents || machine.RunsPreviews)) {
			return errLinkRole
		}
		return nil
	})
	switch {
	case err == nil:
		return handle, nil
	case errors.Is(err, errUnauthenticatedLink):
		return nil, connect.NewError(connect.CodeUnauthenticated, errUnauthenticatedLink)
	case errors.Is(err, errLinkRole):
		return nil, connect.NewError(connect.CodePermissionDenied, errLinkRole)
	default:
		return nil, linkCallError(err)
	}
}

// errServeStreamEnded ends a service stream when the stream of its token ends.
var errServeStreamEnded = errors.New("The stream of this machine ended.")

// Serve carries the server's calls to the machine, a call beside the stream under the rules of
// GetStartInstructions: it presents the current Lgtm-Link-Token of an approved machine, and it ends
// when the stream of that token ends.
func (s *Service) Serve(ctx context.Context, stream *connect.BidiStream[linkv1.ServeRequest, linkv1.ServeResponse]) error {
	handle, err := s.linkCaller(ctx, stream.RequestHeader().Values(linkTokenHeader), serviceCaller)
	if err != nil {
		return err
	}
	if s.serveCalls == nil {
		return connect.NewError(connect.CodeUnimplemented, errors.New("No part answers service streams."))
	}
	life, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stop := context.AfterFunc(handle.ctx, func() { cancel(errServeStreamEnded) })
	defer stop()
	err = s.serveCalls(life, handle.machineID, handle.streamID, serveStream{ctx: life, stream: stream})
	if errors.Is(context.Cause(life), errServeStreamEnded) {
		return connect.NewError(connect.CodeUnavailable, errServeStreamEnded)
	}
	return err
}

// serveStream bounds each write of the service stream by the link's write deadline.
type serveStream struct {
	ctx    context.Context
	stream *connect.BidiStream[linkv1.ServeRequest, linkv1.ServeResponse]
}

func (s serveStream) Receive() (*linkv1.ServeRequest, error) { return s.stream.Receive() }

func (s serveStream) Send(msg *linkv1.ServeResponse) error {
	return transport.Send(s.ctx, func() error { return s.stream.Send(msg) })
}
