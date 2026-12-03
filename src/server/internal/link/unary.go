package link

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	linkTokenHeader   = "Lgtm-Link-Token"
	unaryLinkLimit    = 64 << 10
	instructionsLimit = 32 << 10
)

var errUnauthenticatedLink = store.NewDomainError("The call requires the current connection token.")

// GetStartInstructions returns instructions for a current start, including before AgentStarted.
func (s *Service) GetStartInstructions(ctx context.Context, req *connect.Request[linkv1.GetStartInstructionsRequest]) (*connect.Response[linkv1.GetStartInstructionsResponse], error) {
	msg := req.Msg
	return serveUnaryLink(ctx, s, req.Header().Values(linkTokenHeader),
		validAgentTarget(msg.GetAgentId(), msg.GetStartId()) && proto.Size(msg) <= unaryLinkLimit,
		func(ctx context.Context, tx *store.Tx, state *State, machineID, admittedRun string) (*linkv1.GetStartInstructionsResponse, error) {
			agentState, run, err := readUnaryStart(ctx, tx, machineID, msg.GetAgentId(), msg.GetStartId())
			if err != nil {
				return nil, err
			}
			if !currentUnaryStart(agentState) || (run != "" && run != admittedRun) {
				return nil, wrongUnaryStart()
			}
			var hash []byte
			err = tx.QueryRow(ctx, `
SELECT instructions_sha256 FROM link_start_instructions
WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3`, machineID, msg.GetAgentId(), msg.GetStartId()).Scan(&hash)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("The current start has no instructions."))
			}
			if err != nil {
				return nil, err
			}
			if state.getStartInstructions == nil {
				return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part answers requests for start instructions."))
			}
			reply, err := state.getStartInstructions(ctx, tx, machineID, msg)
			if err != nil {
				return nil, err
			}
			actual := sha256.Sum256([]byte(reply.GetText()))
			if reply == nil || !validReportText(reply.GetText(), instructionsLimit) || !bytes.Equal(actual[:], hash) {
				return nil, connect.NewError(connect.CodeInternal, errors.New("The stored start instructions do not match the command."))
			}
			return reply, nil
		})
}

// CallTool routes a typed tool request from the authenticated producer of a current start.
func (s *Service) CallTool(ctx context.Context, req *connect.Request[linkv1.CallToolRequest]) (*connect.Response[linkv1.CallToolResponse], error) {
	msg := req.Msg
	return serveUnaryLink(ctx, s, req.Header().Values(linkTokenHeader), validCallTool(msg),
		func(ctx context.Context, tx *store.Tx, state *State, machineID, admittedRun string) (*linkv1.CallToolResponse, error) {
			agentState, run, err := readUnaryStart(ctx, tx, machineID, msg.GetAgentId(), msg.GetStartId())
			if err != nil {
				return nil, err
			}
			if !currentUnaryStart(agentState) || msg.GetRunId() != admittedRun {
				return nil, wrongUnaryStart()
			}
			if run != "" && run != admittedRun {
				// A restarted client relays the calls that its keepers held, with its new run. The
				// agent names the older run until the client's inventory adopts the start, so the
				// call waits for that inventory (issue 1870). After it, the start is not current.
				var inventoryReceived bool
				if err := tx.QueryRow(ctx, `
SELECT agent_starts_received FROM link_connections WHERE machine_id = $1`, machineID).Scan(&inventoryReceived); err != nil {
					return nil, err
				}
				if inventoryReceived {
					return nil, wrongUnaryStart()
				}
				return nil, connect.NewError(connect.CodeUnavailable, errors.New("The server has not applied the client's inventory yet."))
			}
			if run == "" {
				return nil, connect.NewError(connect.CodeUnavailable, errors.New("The server has not applied the agent's start yet."))
			}
			if state.callTool == nil {
				return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part answers tool calls."))
			}
			reply, err := state.callTool(ctx, tx, machineID, msg)
			if err == nil && reply.GetResult() == nil {
				return nil, connect.NewError(connect.CodeInternal, errors.New("The tool returned no result or refusal."))
			}
			return reply, err
		})
}

// GetSignIn hands the secret of a sign-in to the machine of the current stream. The part that
// answers decides whether the machine may have it. Neither the request nor the reply is stored or
// logged. Stage 2, part 6.
func (s *Service) GetSignIn(ctx context.Context, req *connect.Request[linkv1.GetSignInRequest]) (*connect.Response[linkv1.GetSignInResponse], error) {
	msg := req.Msg
	return serveUnaryLink(ctx, s, req.Header().Values(linkTokenHeader),
		runUUID.MatchString(msg.GetSignInId()) && proto.Size(msg) <= unaryLinkLimit,
		func(ctx context.Context, tx *store.Tx, state *State, machineID, _ string) (*linkv1.GetSignInResponse, error) {
			get, _ := state.signInHandlers()
			if get == nil {
				return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part answers requests for sign-ins."))
			}
			return get(ctx, tx, machineID, msg)
		})
}

// PutSignIn stores a sign-in that the machine of the current stream read or renewed. Neither the
// request nor the reply is stored or logged. Stage 2, part 6.
func (s *Service) PutSignIn(ctx context.Context, req *connect.Request[linkv1.PutSignInRequest]) (*connect.Response[linkv1.PutSignInResponse], error) {
	msg := req.Msg
	return serveUnaryLink(ctx, s, req.Header().Values(linkTokenHeader), validPutSignIn(msg),
		func(ctx context.Context, tx *store.Tx, state *State, machineID, _ string) (*linkv1.PutSignInResponse, error) {
			_, put := state.signInHandlers()
			if put == nil {
				return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part answers requests for sign-ins."))
			}
			return put(ctx, tx, machineID, msg)
		})
}

// validPutSignIn checks the bounds of the contract: identifiers, and one document of one to
// 32,768 bytes or one token of one to 4,096 printable bytes without spaces.
func validPutSignIn(msg *linkv1.PutSignInRequest) bool {
	if !runUUID.MatchString(msg.GetSignInId()) || (msg.AttemptId != nil && !runUUID.MatchString(msg.GetAttemptId())) ||
		proto.Size(msg) > unaryLinkLimit {
		return false
	}
	switch document := msg.GetDocument().(type) {
	case *linkv1.PutSignInRequest_SessionDocument:
		return len(document.SessionDocument) > 0 && len(document.SessionDocument) <= 32768
	case *linkv1.PutSignInRequest_ClaudeToken:
		token := document.ClaudeToken
		if token == "" || len(token) > 4096 {
			return false
		}
		for i := 0; i < len(token); i++ {
			if token[i] < 0x21 || token[i] > 0x7e {
				return false
			}
		}
		return true
	}
	return false
}

func validCallTool(msg *linkv1.CallToolRequest) bool {
	if !validReportAgent(msg.GetAgentId(), msg.GetStartId(), msg.GetRunId()) ||
		!runUUID.MatchString(msg.GetCallId()) || proto.Size(msg) > unaryLinkLimit {
		return false
	}
	// Every tool of the contract is admitted when its request is present. The values inside it are
	// chosen by the agent, so the answering part checks them against the contract's bounds and
	// returns a typed refusal, which the agent reads. The message as a whole stays within the limit
	// of a unary call, checked above.
	request := msg.ProtoReflect()
	arm := request.WhichOneof(toolArms)
	return arm != nil && arm.Message() != nil && request.Get(arm).Message().IsValid()
}

// toolArms is the choice of tools of CallToolRequest.
var toolArms = (&linkv1.CallToolRequest{}).ProtoReflect().Descriptor().Oneofs().ByName("tool")

// The bounds of ReadAttachment, apart from the 64 kibibytes of the other unary calls. Stage 2, part 8.
const (
	// attachmentRequestLimit bounds a request, which holds three identifiers and an offset.
	attachmentRequestLimit = 1 << 10
	// attachmentDataLimit is the most bytes of one reply.
	attachmentDataLimit = 1 << 20
	// attachmentReplyLimit bounds a reply: its bytes and its other fields.
	attachmentReplyLimit = attachmentDataLimit + 1<<10
)

// ReadAttachment hands the machine of the current stream at most one mebibyte of an attachment
// that a Prompt or Steer of a current start named. The part that answers decides whether the start
// may read it. Neither the request nor the reply is stored. Stage 2, part 8.
func (s *Service) ReadAttachment(ctx context.Context, req *connect.Request[linkv1.ReadAttachmentRequest]) (*connect.Response[linkv1.ReadAttachmentResponse], error) {
	msg := req.Msg
	return serveUnaryLinkWithin(ctx, s, req.Header().Values(linkTokenHeader),
		validAgentTarget(msg.GetAgentId(), msg.GetStartId()) && runUUID.MatchString(msg.GetAttachmentId()) &&
			proto.Size(msg) <= attachmentRequestLimit, attachmentReplyLimit,
		func(ctx context.Context, tx *store.Tx, _ *State, machineID, _ string) (*linkv1.ReadAttachmentResponse, error) {
			// The attachment belongs to the start, not to a run, so a restarted client reads it
			// again before the server applies its inventory.
			agentState, _, err := readUnaryStart(ctx, tx, machineID, msg.GetAgentId(), msg.GetStartId())
			if err != nil {
				return nil, err
			}
			if !currentUnaryStart(agentState) {
				return nil, wrongUnaryStart()
			}
			if s.readAttachment == nil {
				return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part answers requests for attachments."))
			}
			reply, err := s.readAttachment(ctx, tx, machineID, msg)
			if err == nil && len(reply.GetData()) > attachmentDataLimit {
				return nil, connect.NewError(connect.CodeInternal, errors.New("The attachment's reply is too large."))
			}
			return reply, err
		})
}

func serveUnaryLink[Reply any, Message interface {
	*Reply
	proto.Message
}](ctx context.Context, s *Service, tokens []string, valid bool,
	call func(context.Context, *store.Tx, *State, string, string) (Message, error),
) (*connect.Response[Reply], error) {
	return serveUnaryLinkWithin(ctx, s, tokens, valid, unaryLinkLimit, call)
}

// serveUnaryLinkWithin serves a unary call of the link whose reply is at most replyLimit bytes.
func serveUnaryLinkWithin[Reply any, Message interface {
	*Reply
	proto.Message
}](ctx context.Context, s *Service, tokens []string, valid bool, replyLimit int,
	call func(context.Context, *store.Tx, *State, string, string) (Message, error),
) (*connect.Response[Reply], error) {
	if s.streaming == nil || len(tokens) != 1 || len(tokens[0]) != base64.RawURLEncoding.EncodedLen(sha256.Size) {
		return nil, connect.NewError(connect.CodeUnauthenticated, errUnauthenticatedLink)
	}
	hub, state := s.streaming.hub, s.streaming.state
	hash := sha256.Sum256([]byte(tokens[0]))
	handle := hub.connectionForToken(hash)
	if handle == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errUnauthenticatedLink)
	}
	if !valid {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrInvalidMessage)
	}

	var reply Message
	var refusal *connect.Error
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		machine, err := state.registry.Lock(ctx, tx, handle.machineID)
		if errors.Is(err, machines.ErrNoMachine) {
			return errUnauthenticatedLink
		}
		if err != nil {
			return err
		}
		var admittedRun string
		err = tx.QueryRow(ctx, `
SELECT m.admitted_run_id FROM link_machines m
JOIN link_connections c USING (machine_id)
WHERE m.machine_id = $1 AND c.stream_id = $2`, handle.machineID, handle.streamID).Scan(&admittedRun)
		if errors.Is(err, pgx.ErrNoRows) || machine.Approval != machines.ApprovalApproved || hub.connectionForToken(hash) != handle {
			return errUnauthenticatedLink
		}
		if err != nil {
			return err
		}
		reply, err = call(ctx, tx, state, handle.machineID, admittedRun)
		if err == nil && proto.Size(reply) > replyLimit {
			err = connect.NewError(connect.CodeResourceExhausted, errors.New("The link reply is too large."))
		}
		// Store removes foreign error details. Retain the part's explicit RPC refusal across rollback.
		errors.As(err, &refusal)
		return err
	})
	switch {
	case err == nil:
		return connect.NewResponse((*Reply)(reply)), nil
	case refusal != nil:
		return nil, refusal
	case errors.Is(err, errUnauthenticatedLink):
		return nil, connect.NewError(connect.CodeUnauthenticated, errUnauthenticatedLink)
	case errors.Is(err, context.Canceled):
		return nil, connect.NewError(connect.CodeCanceled, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return nil, connect.NewError(connect.CodeDeadlineExceeded, context.DeadlineExceeded)
	default:
		return nil, connect.NewError(connect.CodeUnavailable, errDatabaseUnavailable)
	}
}

func readUnaryStart(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) (state, run string, err error) {
	err = tx.QueryRow(ctx, `
SELECT state, COALESCE(run_id, '') FROM agents
WHERE machine_id = $1 AND id = $2 AND start_id = $3`, machineID, agentID, startID).Scan(&state, &run)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return state, run, err
}

func currentUnaryStart(state string) bool {
	return state == "starting" || state == "working" || state == "idle"
}

func wrongUnaryStart() error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New("The call does not name a current start and run of this machine."))
}
