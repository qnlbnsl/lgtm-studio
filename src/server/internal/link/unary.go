package link

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	linkTokenHeader = "Lgtm-Link-Token"
	unaryLinkLimit  = 64 << 10
	// instructionsLimit is the bound of the composed instructions, the role's text and the
	// guardrail text together. Stage 2, part 10, rule 17.
	instructionsLimit = 52 << 10
	// startFilesReplyLimit bounds a page of GetStartFiles: 256 KiB of the files' contents, and
	// their paths and framing. Stage 2, part 10, rule 23.
	startFilesReplyLimit = 256<<10 + 16<<10
	// startFilesPages bounds the pages of a start's files, whose contents are at most 1 MiB.
	startFilesPages = 64
)

var (
	errUnauthenticatedLink = store.NewDomainError("The call requires the current connection token.")
	errLinkRole            = store.NewDomainError("The machine does not have the required role for this call.")
)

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

// GetStartFiles returns a page of the agent files of a current start, including before
// AgentStarted. Link reads every page from the part and checks the files against the hash that it
// recorded with the start's command, so a page never comes from other files. Stage 2, part 10.
func (s *Service) GetStartFiles(ctx context.Context, req *connect.Request[linkv1.GetStartFilesRequest]) (*connect.Response[linkv1.GetStartFilesResponse], error) {
	msg := req.Msg
	return serveUnaryLinkWithin(ctx, s, req.Header().Values(linkTokenHeader),
		validAgentTarget(msg.GetAgentId(), msg.GetStartId()) && msg.GetPage() < startFilesPages && proto.Size(msg) <= unaryLinkLimit,
		startFilesReplyLimit,
		func(ctx context.Context, tx *store.Tx, state *State, machineID, admittedRun string) (*linkv1.GetStartFilesResponse, error) {
			agentState, run, err := readUnaryStart(ctx, tx, machineID, msg.GetAgentId(), msg.GetStartId())
			if err != nil {
				return nil, err
			}
			if !currentUnaryStart(agentState) || (run != "" && run != admittedRun) {
				return nil, wrongUnaryStart()
			}
			var hash []byte
			err = tx.QueryRow(ctx, `
SELECT files_sha256 FROM link_start_files
WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3`, machineID, msg.GetAgentId(), msg.GetStartId()).Scan(&hash)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("The current start has no agent files."))
			}
			if err != nil {
				return nil, err
			}
			files, _ := state.startFileHandlers()
			if files == nil {
				return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part answers requests for agent files."))
			}
			var all []*linkv1.AgentFile
			var reply *linkv1.GetStartFilesResponse
			for page := uint32(0); ; page++ {
				part, err := files(ctx, tx, machineID, &linkv1.GetStartFilesRequest{AgentId: msg.GetAgentId(), StartId: msg.GetStartId(), Page: page})
				if err != nil {
					return nil, err
				}
				if part.GetPages() == 0 || part.GetPages() > startFilesPages || page >= part.GetPages() {
					return nil, connect.NewError(connect.CodeInternal, errors.New("The stored agent files do not match the command."))
				}
				all = append(all, part.GetFiles()...)
				if page == msg.GetPage() {
					reply = part
				}
				if page+1 == part.GetPages() {
					break
				}
			}
			if reply == nil {
				return nil, connect.NewError(connect.CodeOutOfRange, errors.New("The start's agent files have no such page."))
			}
			if !bytes.Equal(startFilesHash(all), hash) {
				return nil, connect.NewError(connect.CodeInternal, errors.New("The stored agent files do not match the command."))
			}
			return reply, nil
		})
}

// startFilesHash is the hash of a start's files of link revision 4: for each file in the order of
// its path, the path's length as a 4-byte big-endian number, the path, one byte that is 1 for a
// program, the content's length as a 4-byte big-endian number, and the content. A path that comes
// twice or out of order gives no hash.
func startFilesHash(files []*linkv1.AgentFile) []byte {
	h := sha256.New()
	var length [4]byte
	for i, file := range files {
		if i > 0 && files[i-1].GetPath() >= file.GetPath() {
			return nil
		}
		binary.BigEndian.PutUint32(length[:], uint32(len(file.GetPath())))
		h.Write(length[:])
		h.Write([]byte(file.GetPath()))
		if file.GetProgram() {
			h.Write([]byte{1})
		} else {
			h.Write([]byte{0})
		}
		binary.BigEndian.PutUint32(length[:], uint32(len(file.GetContent())))
		h.Write(length[:])
		h.Write(file.GetContent())
	}
	return h.Sum(nil)
}

// GetStartSecrets hands the machine of the current stream the secrets of the tool servers of a
// current start. Neither the request nor the reply is stored or logged. Stage 2, part 10.
func (s *Service) GetStartSecrets(ctx context.Context, req *connect.Request[linkv1.GetStartSecretsRequest]) (*connect.Response[linkv1.GetStartSecretsResponse], error) {
	msg := req.Msg
	return serveUnaryLink(ctx, s, req.Header().Values(linkTokenHeader),
		validAgentTarget(msg.GetAgentId(), msg.GetStartId()) && proto.Size(msg) <= unaryLinkLimit,
		func(ctx context.Context, tx *store.Tx, state *State, machineID, admittedRun string) (*linkv1.GetStartSecretsResponse, error) {
			agentState, run, err := readUnaryStart(ctx, tx, machineID, msg.GetAgentId(), msg.GetStartId())
			if err != nil {
				return nil, err
			}
			if !currentUnaryStart(agentState) || (run != "" && run != admittedRun) {
				return nil, wrongUnaryStart()
			}
			_, secrets := state.startFileHandlers()
			if secrets == nil {
				return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part answers requests for a start's secrets."))
			}
			reply, err := secrets(ctx, tx, machineID, msg)
			if err == nil && len(reply.GetSecrets()) > 64 {
				return nil, connect.NewError(connect.CodeInternal, errors.New("The start names too many secrets."))
			}
			return reply, err
		})
}

type previewKey struct{}
type inspectPreview func(context.Context) (*linkv1.CallToolResponse, error)

// PreparePreview keeps authorization and revision selection inside the link
// transaction. The browser gets the selected snapshot and the original request
// context only after commit, so it cannot block the same machine's event stream.
// The callback must never capture a transaction.
func PreparePreview(ctx context.Context, inspect func(context.Context) (*linkv1.CallToolResponse, error)) (*linkv1.CallToolResponse, error) {
	slot, ok := ctx.Value(previewKey{}).(*inspectPreview)
	if !ok || *slot != nil || inspect == nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("The preview request is unavailable."))
	}
	*slot = inspect
	return &linkv1.CallToolResponse{}, nil
}

// CallTool routes a typed tool request from the authenticated producer of a current start.
func (s *Service) CallTool(ctx context.Context, req *connect.Request[linkv1.CallToolRequest]) (*connect.Response[linkv1.CallToolResponse], error) {
	msg := req.Msg
	var preview inspectPreview
	asking, questions := WithQuestions(ctx)
	defer questions.Close()
	run := func(ctx context.Context, tx *store.Tx, state *State, machineID, admittedRun string) (*linkv1.CallToolResponse, error) {
		agentState, run, err := readUnaryStart(ctx, tx, machineID, msg.GetAgentId(), msg.GetStartId())
		if err != nil {
			return nil, err
		}
		if !currentUnaryStart(agentState) || msg.GetRunId() != admittedRun {
			return nil, wrongUnaryStart()
		}
		if run != "" && run != admittedRun {
			// A restarted runner relays the calls that its keepers held, with its new run. The
			// agent names the older run until the runner's inventory adopts the start, so the
			// call waits for that inventory (issue 1870). After it, the start is not current.
			var inventoryReceived bool
			if err := tx.QueryRow(ctx, `
SELECT agent_starts_received FROM link_connections WHERE machine_id = $1`, machineID).Scan(&inventoryReceived); err != nil {
				return nil, err
			}
			if inventoryReceived {
				return nil, wrongUnaryStart()
			}
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("The server has not applied the runner's inventory yet."))
		}
		if run == "" {
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("The server has not applied the agent's start yet."))
		}
		if msg.GetBrowserTab() != nil {
			if s.browserTab == nil || agentState != "working" {
				return nil, wrongUnaryStart()
			}
			if stopping, err := s.agentStopping(ctx, tx, machineID, msg.GetAgentId(), msg.GetStartId()); err != nil {
				return nil, err
			} else if stopping {
				return nil, wrongUnaryStart()
			}
			if refusal, err := s.authorizeTool(ctx, tx, msg); err != nil {
				return nil, err
			} else if refusal != nil {
				return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: refusal}}, nil
			}
			// The relay must never hold the machine lock while the desktop answers,
			// or write the page content to the normal tool receipt.
			return &linkv1.CallToolResponse{}, nil
		}
		if state.callTool == nil {
			return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part answers tool calls."))
		}
		if msg.GetReadDesignRecord().GetKind() == "preview" || msg.GetReadDesignRecord().GetKind() == "preview_review" || msg.GetCaptureUiPage() != nil || msg.GetCheckUiItem() != nil || msg.GetAddUiFlow() != nil {
			preview = nil
			ctx = context.WithValue(ctx, previewKey{}, &preview)
		}
		reply, err := state.callTool(ctx, tx, machineID, msg)
		// Preserve transport and database retries, but do not mislabel a handler failure
		// as an unavailable database. Never send arbitrary handler text to the caller.
		if err != nil {
			var rpc *connect.Error
			var db *store.Error
			var committed interface{ CommitRefusal() *connect.Error }
			switch {
			case errors.As(err, &rpc), errors.As(err, &db), errors.As(err, &committed), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			case errors.Is(err, pgx.ErrNoRows):
				return nil, connect.NewError(connect.CodeNotFound, errors.New("The tool record no longer exists."))
			default:
				return nil, connect.NewError(connect.CodeInternal, errors.New("The tool handler failed."))
			}
		}
		if err == nil && questions.Open() {
			return nil, connect.NewError(connect.CodeUnavailable, errQuestions)
		}
		if err == nil && preview == nil && reply.GetResult() == nil {
			return nil, connect.NewError(connect.CodeInternal, errors.New("The tool returned no result or refusal."))
		}
		return reply, err
	}
	serve := func() (*connect.Response[linkv1.CallToolResponse], error) {
		return serveUnaryLink(asking, s, req.Header().Values(linkTokenHeader), validCallTool(msg), run)
	}
	response, err := serve()
	// Only an intentional rollback can authorize outside work. A save
	// needs a second round after the editor returns the new document.
	for step := 0; step < 2 && errors.Is(err, errQuestions) && ctx.Err() == nil; step++ {
		questions.Answer(ctx)
		if questions.Finish != nil {
			return s.finishTool(ctx, msg, questions.Finish)
		}
		response, err = serve()
	}
	if err == nil && preview != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		result, err := preview(ctx)
		if err != nil || result.GetResult() == nil {
			return nil, connect.NewError(connect.CodeInternal, errors.New("The preview could not be inspected."))
		}
		if proto.Size(result) > unaryLinkLimit {
			return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("The link reply is too large."))
		}
		return connect.NewResponse(result), nil
	}
	if err == nil && msg.GetBrowserTab() != nil && response.Msg.GetResult() == nil {
		response.Msg = s.browserTab(ctx, msg)
	}
	return response, err
}

// GetSignIn hands the secret of a sign-in to the machine of the current stream. The part that
// answers decides whether the machine may have it. Neither the request nor the reply is stored or
// logged. Stage 2, part 6.
func (s *Service) GetSignIn(ctx context.Context, req *connect.Request[linkv1.GetSignInRequest]) (*connect.Response[linkv1.GetSignInResponse], error) {
	msg := req.Msg
	return serveUnaryLink(ctx, s, req.Header().Values(linkTokenHeader),
		(msg.LocalModelUrl == "" && runUUID.MatchString(msg.GetSignInId()) || msg.LocalModelUrl != "" && msg.SignInId == "" && msg.RenewalId == "") && proto.Size(msg) <= unaryLinkLimit,
		func(ctx context.Context, tx *store.Tx, state *State, machineID, _ string) (*linkv1.GetSignInResponse, error) {
			get, _ := state.signInHandlers()
			if get == nil {
				return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part answers requests for sign-ins."))
			}
			return get(ctx, tx, machineID, msg)
		})
}

// GetPushToken hands push credentials to the machine of the current stream. The provider
// checks which folders the machine may request. The reply is kept out of logs and storage. A clone
// names its operation and no folder, because the folder does not exist yet.
func (s *Service) GetPushToken(ctx context.Context, req *connect.Request[linkv1.GetPushTokenRequest]) (*connect.Response[linkv1.GetPushTokenResponse], error) {
	msg := req.Msg
	clone := msg.GetCloneOperationId() != ""
	valid := runUUID.MatchString(msg.GetFolderId()) &&
		(msg.GetMergeCommandId() == "" || runUUID.MatchString(msg.GetMergeCommandId())) &&
		(msg.GetGitRemoteOperationId() == "" || msg.GetMergeCommandId() == "" && runUUID.MatchString(msg.GetGitRemoteOperationId()))
	if clone {
		valid = msg.GetFolderId() == "" && msg.GetMergeCommandId() == "" && msg.GetGitRemoteOperationId() == "" &&
			runUUID.MatchString(msg.GetCloneOperationId())
	}
	if id := msg.GetCreationOperationId(); id != "" {
		valid = !clone && msg.GetFolderId() == "" && msg.GetMergeCommandId() == "" && msg.GetGitRemoteOperationId() == "" && runUUID.MatchString(id)
	}
	response, err := serveUnaryLink(ctx, s, req.Header().Values(linkTokenHeader),
		valid && proto.Size(msg) <= unaryLinkLimit,
		func(ctx context.Context, tx *store.Tx, _ *State, machineID, _ string) (*linkv1.GetPushTokenResponse, error) {
			if s.getPushToken == nil {
				return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part answers requests for push credentials."))
			}
			return s.getPushToken(ctx, tx, machineID, msg)
		})
	if err != nil {
		return nil, err
	}
	response.Header().Set("Cache-Control", "no-store")
	return response, nil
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

// validPutSignIn checks the identifiers and one bounded session document or printable token.
func validPutSignIn(msg *linkv1.PutSignInRequest) bool {
	if !runUUID.MatchString(msg.GetSignInId()) || (msg.AttemptId != nil && !runUUID.MatchString(msg.GetAttemptId())) ||
		proto.Size(msg) > unaryLinkLimit {
		return false
	}
	switch document := msg.GetDocument().(type) {
	case *linkv1.PutSignInRequest_VerifiedRevision:
		return msg.AttemptId != nil && document.VerifiedRevision > 0
	case *linkv1.PutSignInRequest_SessionDocument:
		return registryhome.ValidSessionSize(document.SessionDocument)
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
			// The attachment belongs to the start, not to a run, so a restarted runner reads it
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
	var refusal, committedRefusal *connect.Error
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
		// All unary calls operate on agents, credentials or a source that an
		// agent host packs. Test machines download assigned sources by stream.
		if !machine.RunsAgents {
			return errLinkRole
		}
		reply, err = call(ctx, tx, state, handle.machineID, admittedRun)
		// Some credential refusals record a state change that must commit before the
		// refusal is sent. Ordinary link errors still roll back the transaction.
		var withChange interface{ CommitRefusal() *connect.Error }
		if errors.As(err, &withChange) {
			committedRefusal = withChange.CommitRefusal()
			return nil
		}
		if err == nil && proto.Size(reply) > replyLimit {
			err = connect.NewError(connect.CodeResourceExhausted, errors.New("The link reply is too large."))
		}
		// Store removes foreign error details. Retain the part's explicit RPC refusal across rollback.
		errors.As(err, &refusal)
		return err
	})
	switch {
	case err == nil && committedRefusal != nil:
		return nil, committedRefusal
	case err == nil:
		return connect.NewResponse((*Reply)(reply)), nil
	case refusal != nil:
		return nil, refusal
	case errors.Is(err, errUnauthenticatedLink):
		return nil, connect.NewError(connect.CodeUnauthenticated, errUnauthenticatedLink)
	case errors.Is(err, errLinkRole):
		return nil, connect.NewError(connect.CodePermissionDenied, errLinkRole)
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
