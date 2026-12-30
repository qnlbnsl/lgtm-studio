// Package checkouts answers FileService and GitService, stage 2, part 9. The website names a
// checkout, never a path of one. The server finds the machine and the path in its records, checks
// each path, and sends the work to the machine as a machine call on its service stream.
package checkouts

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Machines sends machine calls. The hub of service streams implements it.
type Machines interface {
	Call(ctx context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error)
	Online(machineID string) bool
}

// CallIDs gives each changing call the identifier of its receipt. machinecalls.Receipts implements it.
type CallIDs interface {
	CallID(ctx context.Context, header http.Header, procedure string, request proto.Message) (string, error)
}

// Notices stores a notice for an agent in the caller's write. The Agents part implements it.
type Notices interface {
	SendNotice(ctx context.Context, tx *store.Tx, machineID, leadID, workerID, text string) error
}

// Service is the shared part of FileService and GitService.
type Service struct {
	importAssets      importAssets
	adoptAssets       adoptAssets
	importDefinitions importDefinitions
	startImport       startImport
	stageImport       stageImport
	registerTests     registerTests
	modelPolicy       *modelpolicy.Service
	store             *store.Store
	machines          Machines
	callIDs           CallIDs
	notices           Notices
	remoteCommands    RemoteCommands
	remoteCalls       sync.Map
	mutations         sync.Map
}

// New creates the Checkouts part.
func New(s *store.Store, machines Machines, callIDs CallIDs, notices Notices) *Service {
	return &Service{store: s, machines: machines, callIDs: callIDs, notices: notices}
}

// Files returns the handler of FileService. The calls of sprint J answer `unimplemented`.
func (s *Service) Files() lgtmv1connect.FileServiceHandler { return &fileService{Service: s} }

// Git returns the handler of GitService. GenerateCommitMessage of sprint B answers `unimplemented`.
func (s *Service) Git() lgtmv1connect.GitServiceHandler { return &gitService{Service: s} }

type fileService struct {
	*Service
	lgtmv1connect.UnimplementedFileServiceHandler
}

type gitService struct {
	*Service
	lgtmv1connect.UnimplementedGitServiceHandler
}

// The fixed sentences of the part.
const (
	sentencePath           = "The path is not valid."
	sentenceReadOnly       = "The main checkout is read-only here."
	sentenceNoCheckout     = "The checkout was not found."
	sentenceNoTeam         = "The team was not found."
	sentenceNoProject      = "The project or repository was not found."
	sentenceInvalid        = "The request is not valid."
	sentenceFileChanged    = "The file changed since you opened it."
	sentenceTooLarge       = "The file is larger than 64 MiB."
	sentenceExists         = "The path already exists."
	sentenceFolderChanged  = "The folder changed since you opened it."
	sentenceDirty          = "The checkout has uncommitted changes."
	sentenceAgentWorking   = "The agent of this checkout is working."
	sentenceNotIntegrable  = "The team cannot be integrated yet."
	sentenceConflict       = "The conflict changed."
	sentenceBusy           = "The machine is busy."
	sentenceMachineFailed  = "The machine could not complete the call."
	sentenceNoParent       = "The checkout has no parent branch."
	sentenceNoTeamBranch   = "The team has no branch to integrate."
	sentenceNoLeadWorktree = "The project lead has no worktree to integrate into."
)

func refuse(code connect.Code, sentence string) error {
	return connect.NewError(code, errors.New(sentence))
}

func invalidPath() error { return refuse(connect.CodeInvalidArgument, sentencePath) }

func readOnly() error { return refuse(connect.CodeFailedPrecondition, sentenceReadOnly) }

// overrides replaces the machine's sentence of an error kind for one call.
type overrides map[linkv1.CallErrorKind]string

// callError maps the error of a machine call to the code of the website's call, as the contract's
// comment of FileService lists them.
func callError(failure *linkv1.CallError, own overrides) error {
	kind := failure.GetKind()
	detail := failure.GetDetail()
	if sentence, ok := own[kind]; ok {
		detail = sentence
	}
	if detail == "" || len(detail) > 256 {
		detail = sentenceMachineFailed
	}
	switch kind {
	case linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND:
		return refuse(connect.CodeNotFound, detail)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE:
		return invalidPath()
	case linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY,
		linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY,
		linkv1.CallErrorKind_CALL_ERROR_KIND_NO_MERGE:
		return refuse(connect.CodeFailedPrecondition, detail)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED:
		return refuse(connect.CodeAborted, detail+machinecalls.KeptFile(failure))
	case linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE:
		return refuse(connect.CodeResourceExhausted, detail)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS:
		return refuse(connect.CodeAlreadyExists, sentenceExists)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED:
		return refuse(connect.CodeAborted, sentenceFolderChanged)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY:
		// The machine refuses another call as the server refuses a 65th one.
		return refuse(connect.CodeResourceExhausted, sentenceBusy)
	default:
		return refuse(connect.CodeInternal, detail)
	}
}

// call is one machine call of a website call.
type call struct {
	checkout checkout
	// header and request carry the request key of a changing call.
	header    http.Header
	procedure string
	request   proto.Message
	upload    []byte
	download  int
	own       overrides
}

// run sends the call and returns the reply, with the bytes after it. A changing call takes the
// identifier of its receipt first. An error arm becomes the call's error.
func (s *Service) run(ctx context.Context, c call, build func(*linkv1.MachineCall)) (machinecalls.Result, error) {
	msg := &linkv1.MachineCall{CheckoutPath: c.checkout.path}
	build(msg)
	if s.remoteCommands != nil && (msg.Changes || c.header != nil) {
		release, err := s.keepLocalMutation(ctx, c.checkout)
		if err != nil {
			return machinecalls.Result{}, err
		}
		defer release()
	}
	if c.header != nil {
		id, err := s.callIDs.CallID(ctx, c.header, c.procedure, c.request)
		if err != nil {
			return machinecalls.Result{}, err
		}
		msg.CallId = id
		msg.Changes = true
	}
	result, err := s.machines.Call(ctx, c.checkout.machineID, machinecalls.Request{Call: msg, Upload: c.upload, Download: c.download})
	if err != nil {
		return machinecalls.Result{}, callTransportError(err)
	}
	if failure := result.Reply.GetError(); failure != nil {
		return machinecalls.Result{}, callError(failure, c.own)
	}
	if result.EndError != nil {
		return machinecalls.Result{}, callError(result.EndError, c.own)
	}
	return result, nil
}

// callTransportError keeps the hub's refusals and maps a context's end.
func callTransportError(err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	if public := publicerr.Of(err); public != nil {
		return public
	}
	return refuse(connect.CodeUnavailable, sentenceMachineFailed)
}

// notify stores a notice for the agent of an agent's checkout. A main checkout has no agent.
func (s *Service) notify(ctx context.Context, c checkout, text string) {
	if c.agentID == "" || s.notices == nil {
		return
	}
	// The change was made, so a notice that could not be stored does not fail the call.
	_ = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		// The notice is about the agent's own worktree, so it names the agent as its subject.
		return s.notices.SendNotice(ctx, tx, c.machineID, c.agentID, c.agentID, text)
	})
}

func (s *Service) SetModelPolicy(policy *modelpolicy.Service) { s.modelPolicy = policy }
