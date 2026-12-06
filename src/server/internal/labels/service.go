// Package labels keeps the labels on files of each repository and answers their calls of
// FileService, stage 2, part 9, sprint J. The owner labels a path of a repository "Personal" or
// "Scratch". The server keeps the label per repository and sends every label of a repository to
// each machine that holds a folder of it, in the command FileLabels, after each change and after
// each Welcome. A personal file is hidden from agents, and an agent asks for a copy with the tool
// request_personal_file, which is a permission request of the action "Personal file". A scratch
// file stays out of Git and moves to the archive of its machine, which the archive calls read.
package labels

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"path"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// topic is the feed topic of labels. Its scope is the repository, and its key the path.
const topic = "file_labels"

// Commands stores a command for a machine in the caller's write, which holds the machine's lock.
// Link's state implements it.
type Commands interface {
	EnqueueCommand(ctx context.Context, tx *store.Tx, machineID string, action *linkv1.Command, ttl time.Duration) (string, error)
}

// Machines sends machine calls. The hub of service streams implements it.
type Machines interface {
	Call(ctx context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error)
	Online(machineID string) bool
}

// CallIDs gives each changing call the identifier of its receipt. machinecalls.Receipts implements it.
type CallIDs interface {
	CallID(ctx context.Context, header http.Header, procedure string, request proto.Message) (string, error)
}

// Lock locks a machine in the caller's write when it exists, and reports whether it is approved.
type Lock func(ctx context.Context, tx *store.Tx, machineID string) (bool, error)

// PersonalRequests stores the requests of the action "Personal file". The Requests part
// implements it.
type PersonalRequests interface {
	AskPersonalFile(ctx context.Context, tx *store.Tx, machineID, agentID, path string) (string, error)
}

// Options are what the part needs of the server around it.
type Options struct {
	Store    *store.Store
	Sessions *auth.Sessions
	Follower *store.Follower
	// Shutdown ends every watch when it ends.
	Shutdown context.Context
	Commands Commands
	Lock     Lock
	Machines Machines
	CallIDs  CallIDs
	Requests PersonalRequests
}

// Service keeps the labels.
type Service struct {
	options Options
}

// New creates the Labels part.
func New(options Options) *Service { return &Service{options: options} }

// SetMachines installs the hub of service streams and the receipts of changing calls, which exist
// after Link's parts are sealed. Call it once, before the server serves.
func (s *Service) SetMachines(machines Machines, callIDs CallIDs) {
	s.options.Machines, s.options.CallIDs = machines, callIDs
}

// The fixed sentences of the part.
const (
	sentencePath           = "The path is not valid."
	sentenceInvalid        = "The request is not valid."
	sentenceInGit          = "The file is in Git."
	sentenceNoRepository   = "The repository was not found."
	sentenceNoCheckout     = "The checkout was not found."
	sentenceTooMany        = "The repository has too many labels."
	sentenceNotConnected   = "The machine is not connected."
	sentenceMachineFailed  = "The machine could not complete the call."
	sentenceExists         = "The path already exists."
	sentenceBusy           = "The machine is busy."
	sentenceNotPersonal    = "The file is not labelled personal."
	sentenceAgentNotFound  = "The agent was not found on this machine."
	sentenceAskedPrefix    = "A copy of "
	sentenceAskedSuffix    = " waits for the owner's answer. A message tells you the answer."
	sentenceDeniedPrefix   = "The owner denied a copy of "
	maxSentencePathBytes   = 512
	errWatchStoppingString = "The server is stopping."
)

var (
	errInvalid       = store.NewDomainError(sentenceInvalid)
	errNoRepository  = store.NewDomainError(sentenceNoRepository)
	errTooMany       = store.NewDomainError(sentenceTooMany)
	errWatchStopping = errors.New(errWatchStoppingString)
)

func refuse(code connect.Code, sentence string) error {
	return connect.NewError(code, errors.New(sentence))
}

// publicError maps an error of the part to its code and sentence.
func publicError(err error) error {
	var ce *connect.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ce):
		return ce
	case errors.Is(err, errInvalid):
		return refuse(connect.CodeInvalidArgument, sentenceInvalid)
	case errors.Is(err, errNoRepository):
		return refuse(connect.CodeNotFound, sentenceNoRepository)
	case errors.Is(err, errNoCheckout):
		return refuse(connect.CodeNotFound, sentenceNoCheckout)
	case errors.Is(err, errTooMany):
		return refuse(connect.CodeResourceExhausted, sentenceTooMany)
	case errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, store.ErrRequestKeyConflict)
	}
	return publicerr.OrUnreachable(err)
}

// Files returns FileService with the calls of labels and the labels of a listing, around the
// checkouts' own handler.
func (s *Service) Files(inner lgtmv1connect.FileServiceHandler) lgtmv1connect.FileServiceHandler {
	return &files{FileServiceHandler: inner, s: s}
}

type files struct {
	lgtmv1connect.FileServiceHandler
	s *Service
}

// ListFolder lists a folder of a checkout, and gives each entry the label that covers it in the
// checkout's repository.
func (f *files) ListFolder(ctx context.Context, req *connect.Request[lgtmv1.ListFolderRequest]) (*connect.Response[lgtmv1.ListFolderResponse], error) {
	res, err := f.FileServiceHandler.ListFolder(ctx, req)
	if err != nil || len(res.Msg.GetEntries()) == 0 {
		return res, err
	}
	var labels map[string]lgtmv1.FileLabel
	err = f.s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		repositoryID, _, err := checkoutRepository(ctx, tx, req.Msg.GetCheckout())
		if err != nil {
			return err
		}
		labels, err = labelMap(ctx, tx, repositoryID)
		return err
	})
	if errors.Is(err, errNoCheckout) || errors.Is(err, errInvalid) {
		// The listing found the checkout, so it went away since. The listing stays without labels.
		return res, nil
	}
	if err != nil {
		return nil, publicError(err)
	}
	for _, entry := range res.Msg.GetEntries() {
		entry.Label = covering(labels, path.Join(req.Msg.GetPath(), entry.GetName()))
	}
	return res, nil
}

// SetFileLabel labels a path of a repository, or removes its label. A scratch label on a path that
// Git tracks is refused. A change raises the revision and sends every label of the repository to
// each machine that holds a folder of it.
func (f *files) SetFileLabel(ctx context.Context, req *connect.Request[lgtmv1.SetFileLabelRequest]) (*connect.Response[lgtmv1.SetFileLabelResponse], error) {
	msg := req.Msg
	repositoryID, labelled, label := msg.GetRepositoryId(), msg.GetPath(), msg.GetLabel()
	if !validIdentifier(repositoryID) {
		return nil, publicError(errInvalid)
	}
	if !validPath(labelled) {
		return nil, refuse(connect.CodeInvalidArgument, sentencePath)
	}
	switch label {
	case lgtmv1.FileLabel_FILE_LABEL_UNSPECIFIED, lgtmv1.FileLabel_FILE_LABEL_PERSONAL, lgtmv1.FileLabel_FILE_LABEL_SCRATCH:
	default:
		return nil, publicError(errInvalid)
	}
	if label == lgtmv1.FileLabel_FILE_LABEL_SCRATCH {
		tracked, err := f.s.tracked(ctx, repositoryID, labelled)
		if err != nil {
			return nil, err
		}
		if tracked {
			return nil, refuse(connect.CodeFailedPrecondition, sentenceInGit)
		}
	}
	_, err := f.s.writeOnce(ctx, req.Header(), lgtmv1connect.FileServiceSetFileLabelProcedure, msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			return []byte{}, f.s.setLabel(ctx, tx, repositoryID, labelled, label)
		})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.SetFileLabelResponse{}), nil
}

// setLabel stores a label in the caller's write and sends the repository's labels. A label that
// does not change leaves everything as it is.
func (s *Service) setLabel(ctx context.Context, tx *store.Tx, repositoryID, labelled string, label lgtmv1.FileLabel) error {
	exists, err := repositoryExists(ctx, tx, repositoryID)
	if err != nil {
		return err
	}
	if !exists {
		return errNoRepository
	}
	// Changes of one repository wait for each other, so that revisions follow the changes.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('file_labels:' || $1, 0))`, repositoryID); err != nil {
		return err
	}
	current, err := readLabel(ctx, tx, repositoryID, labelled)
	if err != nil || current == label {
		return err
	}
	change := store.Saved
	if label == lgtmv1.FileLabel_FILE_LABEL_UNSPECIFIED {
		change = store.Removed
		if _, err := tx.Exec(ctx, `DELETE FROM file_labels WHERE repository_id = $1 AND path = $2`, repositoryID, labelled); err != nil {
			return err
		}
	} else if _, err := tx.Exec(ctx, `
INSERT INTO file_labels (repository_id, path, label) VALUES ($1, $2, $3)
ON CONFLICT (repository_id, path) DO UPDATE SET label = EXCLUDED.label`, repositoryID, labelled, int16(label)); err != nil {
		return err
	}
	list, err := readLabels(ctx, tx, repositoryID)
	if err != nil {
		return err
	}
	if len(list) > maxLabels || proto.Size(labelsCommand(folder{id: maxFolderID, path: maxCheckoutPath, roots: maxRoots}, ^uint64(0), list).GetFileLabels()) > maxLabelsBytes {
		return errTooMany
	}
	revision, err := nextRevision(ctx, tx, repositoryID)
	if err != nil {
		return err
	}
	if err := tx.Record(store.ChangeRef{Topic: topic, Scope: repositoryID, Key: labelled, Change: change}); err != nil {
		return err
	}
	return s.sendLabels(ctx, tx, repositoryID, revision, list)
}

// tracked asks a machine of the repository whether Git tracks a path in its main checkout. The
// listing of the path's folder marks each entry, and a folder with anything tracked in it is
// tracked. A path that does not exist is not tracked.
func (s *Service) tracked(ctx context.Context, repositoryID, labelled string) (bool, error) {
	var list []folder
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		exists, err := repositoryExists(ctx, tx, repositoryID)
		if err != nil {
			return err
		}
		if !exists {
			return errNoRepository
		}
		list, err = repositoryFolders(ctx, tx, repositoryID)
		return err
	})
	if err != nil {
		return false, publicError(err)
	}
	var chosen *folder
	for i := range list {
		if s.options.Machines.Online(list[i].machineID) {
			chosen = &list[i]
			break
		}
	}
	if chosen == nil {
		if len(list) == 0 {
			// A repository without a folder holds no checkout, so nothing of it is tracked.
			return false, nil
		}
		return false, refuse(connect.CodeUnavailable, sentenceNotConnected)
	}
	parent, name := path.Split(labelled)
	parent = path.Clean("/" + parent)[1:]
	result, err := s.options.Machines.Call(ctx, chosen.machineID, machinecalls.Request{Call: &linkv1.MachineCall{
		CheckoutPath: chosen.path, Kind: &linkv1.MachineCall_ListFolder{ListFolder: &linkv1.ListFolder{Path: parent}},
	}})
	if err != nil {
		return false, transportError(err)
	}
	if failure := result.Reply.GetError(); failure != nil {
		if failure.GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
			return false, nil
		}
		return false, callError(failure)
	}
	reply := result.Reply.GetListFolder()
	if reply == nil {
		return false, refuse(connect.CodeInternal, sentenceMachineFailed)
	}
	for _, entry := range reply.GetEntries() {
		if entry.GetName() == name {
			return trackedMark(entry.GetMark()), nil
		}
	}
	return false, nil
}

// trackedMark reports whether Git tracks an entry with the mark.
func trackedMark(mark linkv1.GitMark) bool {
	switch mark {
	case linkv1.GitMark_GIT_MARK_UNSPECIFIED, linkv1.GitMark_GIT_MARK_UNTRACKED, linkv1.GitMark_GIT_MARK_IGNORED:
		return false
	}
	return true
}

// writeOnce runs a changing call once under its request key, which the call requires.
func (s *Service) writeOnce(ctx context.Context, header http.Header, procedure string, request proto.Message,
	apply func(context.Context, *store.Tx) ([]byte, error)) ([]byte, error) {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, store.ErrInvalidRequestKey
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(request)
	if err != nil {
		return nil, errInvalid
	}
	fingerprint := binary.BigEndian.AppendUint64(nil, uint64(len(procedure)))
	fingerprint = append(fingerprint, procedure...)
	fingerprint = append(fingerprint, encoded...)
	const version = 1
	return s.options.Store.WriteOnce(ctx, store.Request{
		Key: keys[0], Caller: "owner", Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}, apply)
}

// WatchFileLabels sends every label of a repository, then each change.
func (f *files) WatchFileLabels(ctx context.Context, req *connect.Request[lgtmv1.WatchFileLabelsRequest], stream *connect.ServerStream[lgtmv1.WatchFileLabelsResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	s := f.s
	repositoryID := req.Msg.GetRepositoryId()
	if !validIdentifier(repositoryID) {
		return publicError(errInvalid)
	}
	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return watchError(watch.ErrWatchUnauthorized, false)
	}
	if shutdown := s.options.Shutdown; shutdown != nil {
		if shutdown.Err() != nil {
			return watchError(errWatchStopping, false)
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(shutdown, func() { cancel(errWatchStopping) })
		defer stop()
	}
	if s.options.Follower == nil || s.options.Sessions == nil {
		return watchError(store.ErrFeedUnavailable, false)
	}
	source := watch.Source[*lgtmv1.LabeledPath]{
		Topic: topic,
		Scope: repositoryID,
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.options.Sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.LabeledPath, error) {
			exists, err := repositoryExists(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			if !exists {
				return nil, errNoRepository
			}
			return readLabels(ctx, tx, repositoryID)
		},
		Load: func(ctx context.Context, tx *store.ReadTx, key string) (*lgtmv1.LabeledPath, bool, error) {
			label, err := readLabel(ctx, tx, repositoryID, key)
			if err != nil || label == lgtmv1.FileLabel_FILE_LABEL_UNSPECIFIED {
				return nil, false, err
			}
			return &lgtmv1.LabeledPath{Path: key, Label: label}, true, nil
		},
	}
	sentSnapshot := false
	err := watch.Serve(ctx, s.options.Store, s.options.Follower, source, func(ctx context.Context, message watch.Message[*lgtmv1.LabeledPath]) error {
		response := &lgtmv1.WatchFileLabelsResponse{Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &lgtmv1.WatchFileLabelsResponse_All{All: &lgtmv1.LabeledPathList{Paths: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &lgtmv1.WatchFileLabelsResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &lgtmv1.WatchFileLabelsResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		err := transport.Send(ctx, func() error { return stream.Send(response) })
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

// archiveFolder finds the folder of the checkout's repository on the checkout's machine.
func (s *Service) archiveFolder(ctx context.Context, ref *lgtmv1.CheckoutRef) (folder, error) {
	var found folder
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		_, found, err = checkoutRepository(ctx, tx, ref)
		return err
	})
	if err == nil && found.id == "" {
		err = errNoCheckout
	}
	return found, publicError(err)
}

// ListArchive lists the archived scratch files of the checkout's repository on its machine.
func (f *files) ListArchive(ctx context.Context, req *connect.Request[lgtmv1.ListArchiveRequest]) (*connect.Response[lgtmv1.ListArchiveResponse], error) {
	where, err := f.s.archiveFolder(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := f.s.call(ctx, where, nil, func(m *linkv1.MachineCall) {
		m.Kind = &linkv1.MachineCall_ListArchive{ListArchive: &linkv1.ListArchive{FolderTarget: foldertarget.Attached(where.id, where.roots)}}
	})
	if err != nil {
		return nil, err
	}
	reply := result.Reply.GetListArchive()
	if reply == nil {
		return nil, refuse(connect.CodeInternal, sentenceMachineFailed)
	}
	res := &lgtmv1.ListArchiveResponse{}
	for _, file := range reply.GetFiles() {
		res.Files = append(res.Files, &lgtmv1.ArchivedFile{Path: file.GetPath(), Size: file.GetSize(), ChangedAt: file.GetChangedAt()})
	}
	return connect.NewResponse(res), nil
}

// RestoreArchived moves an archived scratch file back to its path when that path is free.
func (f *files) RestoreArchived(ctx context.Context, req *connect.Request[lgtmv1.RestoreArchivedRequest]) (*connect.Response[lgtmv1.RestoreArchivedResponse], error) {
	restored := req.Msg.GetPath()
	if !validPath(restored) {
		return nil, refuse(connect.CodeInvalidArgument, sentencePath)
	}
	where, err := f.s.archiveFolder(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	id, err := f.s.options.CallIDs.CallID(ctx, req.Header(), lgtmv1connect.FileServiceRestoreArchivedProcedure, req.Msg)
	if err != nil {
		return nil, err
	}
	result, err := f.s.call(ctx, where, &id, func(m *linkv1.MachineCall) {
		m.Kind = &linkv1.MachineCall_RestoreArchived{RestoreArchived: &linkv1.RestoreArchived{
			Path: restored, FolderTarget: foldertarget.Attached(where.id, where.roots),
		}}
	})
	if err != nil {
		return nil, err
	}
	if result.Reply.GetRestoreArchived() == nil {
		return nil, refuse(connect.CodeInternal, sentenceMachineFailed)
	}
	return connect.NewResponse(&lgtmv1.RestoreArchivedResponse{}), nil
}

// call sends a machine call for a folder. A changing call carries the identifier of its receipt.
func (s *Service) call(ctx context.Context, where folder, changeID *string, build func(*linkv1.MachineCall)) (machinecalls.Result, error) {
	msg := &linkv1.MachineCall{CheckoutPath: where.path}
	build(msg)
	if changeID != nil {
		msg.CallId, msg.Changes = *changeID, true
	}
	result, err := s.options.Machines.Call(ctx, where.machineID, machinecalls.Request{Call: msg})
	if err != nil {
		return machinecalls.Result{}, transportError(err)
	}
	if failure := result.Reply.GetError(); failure != nil {
		return machinecalls.Result{}, callError(failure)
	}
	return result, nil
}

// transportError keeps the hub's refusals and maps any other failure.
func transportError(err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	if public := publicerr.Of(err); public != nil {
		return public
	}
	return refuse(connect.CodeUnavailable, sentenceMachineFailed)
}

// callError maps the error of a machine call to the code of the website's call.
func callError(failure *linkv1.CallError) error {
	detail := failure.GetDetail()
	if detail == "" || len(detail) > 256 {
		detail = sentenceMachineFailed
	}
	switch failure.GetKind() {
	case linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND:
		return refuse(connect.CodeNotFound, detail)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE:
		return refuse(connect.CodeInvalidArgument, sentencePath)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS:
		return refuse(connect.CodeAlreadyExists, sentenceExists)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY, linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY,
		linkv1.CallErrorKind_CALL_ERROR_KIND_NO_MERGE:
		return refuse(connect.CodeFailedPrecondition, detail)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED, linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED:
		return refuse(connect.CodeAborted, detail)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE:
		return refuse(connect.CodeResourceExhausted, detail)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY:
		return refuse(connect.CodeResourceExhausted, sentenceBusy)
	default:
		return refuse(connect.CodeInternal, detail)
	}
}

// RequestPersonalFile answers the tool request_personal_file of a working agent, in Link's write,
// which holds the lock of the agent's machine. The path must be labelled "Personal" in the agent's
// repository. The first call stores a permission request of the action "Personal file" and tells
// the agent that the owner was asked; the owner's answer reaches the agent as a message. The next
// call after "Allow once" returns the path in copy_path, once, and the client copies that file into
// the agent's attachment folder and returns the copy's path in its place. The next call after
// "Deny" returns a refusal, once. A request that closed without the owner's answer is asked again.
func (s *Service) RequestPersonalFile(ctx context.Context, tx *store.Tx, machineID, agentID string, req *linkv1.RequestPersonalFileRequest) (*linkv1.RequestPersonalFileResult, error) {
	asked := req.GetPath()
	if !validPath(asked) {
		return nil, invalidTool(sentencePath)
	}
	repositoryID, err := agentRepository(ctx, tx, agentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, Sentence: sentenceAgentNotFound}
	}
	if err != nil {
		return nil, err
	}
	labels, err := labelMap(ctx, tx, repositoryID)
	if err != nil {
		return nil, err
	}
	if covering(labels, asked) != lgtmv1.FileLabel_FILE_LABEL_PERSONAL {
		return nil, invalidTool(sentenceNotPersonal)
	}
	var requestID string
	err = tx.QueryRow(ctx, `
SELECT request_id FROM personal_file_requests WHERE agent_id = $1 AND path = $2 AND NOT handed
ORDER BY request_id COLLATE "C" DESC LIMIT 1 FOR UPDATE`, agentID, asked).Scan(&requestID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if requestID != "" {
		state, err := requests.ReadPersonalFile(ctx, tx, requestID)
		if err != nil {
			return nil, err
		}
		if state == requests.PersonalFileOpen {
			return nil, askedRefusal(asked)
		}
		if _, err := tx.Exec(ctx, `UPDATE personal_file_requests SET handed = true WHERE request_id = $1`, requestID); err != nil {
			return nil, err
		}
		switch state {
		case requests.PersonalFileAllowed:
			return &linkv1.RequestPersonalFileResult{CopyPath: asked}, nil
		case requests.PersonalFileDenied:
			return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER,
				Sentence: sentenceDeniedPrefix + shortPath(asked) + "."}
		}
	}
	if s.options.Requests == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("The Requests part is not installed."))
	}
	id, err := s.options.Requests.AskPersonalFile(ctx, tx, machineID, agentID, asked)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO personal_file_requests (request_id, agent_id, path) VALUES ($1, $2, $3)`,
		id, agentID, asked); err != nil {
		return nil, err
	}
	return nil, askedRefusal(asked)
}

func invalidTool(sentence string) error {
	return &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: sentence}
}

// askedRefusal tells the agent that the owner was asked. A tool's reply is final for its call, so
// the waiting is a refusal that the agent reads.
func askedRefusal(asked string) error {
	return &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER,
		Sentence: sentenceAskedPrefix + shortPath(asked) + sentenceAskedSuffix}
}

// shortPath cuts a long path for a sentence at a whole character.
func shortPath(p string) string {
	if len(p) <= maxSentencePathBytes {
		return p
	}
	cut := maxSentencePathBytes
	for cut > 0 && p[cut]&0xC0 == 0x80 {
		cut--
	}
	return p[:cut] + "…"
}
