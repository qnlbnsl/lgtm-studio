package checkouts

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	remoteSucceeded   = webv1.GitRemoteState_GIT_REMOTE_STATE_SUCCEEDED
	remoteUpToDate    = webv1.GitRemoteState_GIT_REMOTE_STATE_UP_TO_DATE
	remoteNoUpstream  = webv1.GitRemoteState_GIT_REMOTE_STATE_NO_UPSTREAM
	remoteChanged     = webv1.GitRemoteState_GIT_REMOTE_STATE_CHANGED
	remoteDirty       = webv1.GitRemoteState_GIT_REMOTE_STATE_DIRTY
	remoteBusy        = webv1.GitRemoteState_GIT_REMOTE_STATE_BUSY
	remoteFailed      = webv1.GitRemoteState_GIT_REMOTE_STATE_FAILED
	remoteUnknown     = webv1.GitRemoteState_GIT_REMOTE_STATE_UNKNOWN
	remoteProtected   = webv1.GitRemoteState_GIT_REMOTE_STATE_PROTECTED
	remoteUnsupported = webv1.GitRemoteState_GIT_REMOTE_STATE_UNSUPPORTED
	remotePending     = webv1.GitRemoteState_GIT_REMOTE_STATE_PENDING

	remoteFetch = webv1.GitRemoteOperation_GIT_REMOTE_OPERATION_FETCH
	remotePush  = webv1.GitRemoteOperation_GIT_REMOTE_OPERATION_PUSH

	remotePushTTL      = 2 * time.Minute
	remoteOwner        = "owner"
	sentenceRemoteBusy = "The checkout has a Git operation in progress."
)

// RemoteCommands queues publications under the machine lock. Link implements it.
type RemoteCommands interface {
	EnqueueCommand(context.Context, *store.Tx, string, *linkv1.Command, time.Duration) (string, error)
}

// SetRemoteCommands connects the checkout service to the publisher's durable queue.
func (s *Service) SetRemoteCommands(commands RemoteCommands) { s.remoteCommands = commands }

type remoteOperation struct {
	id, machineID, folderID, path string
	state                         webv1.GitRemoteState
	head                          *string
	failure                       string
	dispatched                    bool
}

type checkoutMutationKey struct{ machine, path string }

func (s *Service) keepMutation(c checkout) (func(), bool) {
	key := checkoutMutationKey{machine: c.machineID, path: c.path}
	if _, held := s.mutations.LoadOrStore(key, struct{}{}); held {
		return nil, false
	}
	return func() { s.mutations.Delete(key) }, true
}

func remoteActive(ctx context.Context, q querier, c checkout) (bool, error) {
	var active bool
	err := q.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM git_remote_operations
WHERE machine_id = $1 AND md5(checkout_path) = md5($2) AND state IN (9, 12))`, c.machineID, c.path).Scan(&active)
	return active, err
}

func (s *Service) keepLocalMutation(ctx context.Context, c checkout) (func(), error) {
	release, held := s.keepMutation(c)
	if !held {
		return nil, refuse(connect.CodeResourceExhausted, sentenceRemoteBusy)
	}
	var active bool
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		active, err = remoteActive(ctx, tx, c)
		return err
	})
	if err != nil {
		release()
		return nil, publicerr.OrUnreachable(err)
	}
	if active {
		release()
		return nil, refuse(connect.CodeResourceExhausted, sentenceRemoteBusy)
	}
	return release, nil
}

func (op remoteOperation) response() *connect.Response[webv1.OperateGitRemoteResponse] {
	return connect.NewResponse(&webv1.OperateGitRemoteResponse{OperationId: op.id, State: op.state, Head: op.head, Failure: op.failure})
}

func validRemoteRequest(msg *webv1.OperateGitRemoteRequest) bool {
	if msg.GetOperation() < remoteFetch || msg.GetOperation() > remotePush ||
		!link.ValidGitBranch(msg.GetExpectedBranch()) || !objectName.MatchString(msg.GetExpectedHead()) {
		return false
	}
	upstream := msg.GetUpstream()
	if upstream == nil {
		return true
	}
	return link.ValidGitUpstream(upstream.GetRemote(), upstream.GetRef())
}

func remoteSpec(msg *webv1.OperateGitRemoteRequest) *linkv1.GitRemoteSpec {
	return &linkv1.GitRemoteSpec{
		StudioSetup: msg.GetStudioSetup(), ExpectedBranch: msg.GetExpectedBranch(),
		ExpectedHead: msg.GetExpectedHead(),
		Upstream:     &linkv1.GitUpstream{Remote: msg.GetUpstream().GetRemote(), Ref: msg.GetUpstream().GetRef()},
	}
}

func (s *gitService) OperateGitRemote(ctx context.Context, req *connect.Request[webv1.OperateGitRemoteRequest]) (*connect.Response[webv1.OperateGitRemoteResponse], error) {
	msg := req.Msg
	if !validRemoteRequest(msg) {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	id, err := s.acceptRemote(ctx, req.Header(), msg)
	if err != nil {
		return nil, err
	}
	op, err := s.readRemote(ctx, id)
	if err != nil {
		return nil, err
	}
	if op.state == remoteUnknown || op.state == remotePending && msg.GetOperation() != remotePush {
		return s.callRemote(ctx, op, msg)
	}
	return op.response(), nil
}

func (s *Service) acceptRemote(ctx context.Context, header http.Header, msg *webv1.OperateGitRemoteRequest) (string, error) {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return "", refuse(connect.CodeInvalidArgument, store.ErrInvalidRequestKey.Error())
	}
	fingerprint, err := proto.MarshalOptions{Deterministic: true}.Marshal(msg)
	if err != nil {
		return "", refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	var refusal *connect.Error
	var release func()
	defer func() {
		if release != nil {
			release()
		}
	}()
	id, err := s.store.WriteOnceRetained(ctx, store.Request{
		Caller: remoteOwner, Key: keys[0], Procedure: lgtmv1connect.GitServiceOperateGitRemoteProcedure,
		ReceiptSafe: true, FingerprintVersion: 1, Fingerprints: map[int16][]byte{1: fingerprint},
	}, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		id, err := s.startRemote(ctx, tx, msg, func(c checkout) bool {
			var held bool
			release, held = s.keepMutation(c)
			return held
		})
		errors.As(err, &refusal)
		return id, err
	}, nil)
	switch {
	case err == nil:
		return string(id), nil
	case refusal != nil:
		return "", refusal
	case errors.Is(err, store.ErrInvalidRequestKey):
		return "", refuse(connect.CodeInvalidArgument, err.Error())
	case errors.Is(err, store.ErrRequestKeyConflict):
		return "", refuse(connect.CodeAlreadyExists, err.Error())
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return "", refuse(connect.CodeFailedPrecondition, err.Error())
	default:
		return "", publicerr.OrUnreachable(err)
	}
}

func (s *Service) startRemote(ctx context.Context, tx *store.Tx, msg *webv1.OperateGitRemoteRequest, keep func(checkout) bool) ([]byte, error) {
	c, err := lookupCheckout(ctx, tx, msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	if c.readOnly() != msg.StudioSetup || msg.StudioSetup && msg.Operation != remotePush {
		return nil, readOnly()
	}

	// This is the same row lock the outbox and the agent transitions hold.
	var machineID string
	err = tx.QueryRow(ctx, `SELECT id FROM machines WHERE id = $1 FOR NO KEY UPDATE`, c.machineID).Scan(&machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, machinecalls.NotConnected()
	}
	if err != nil {
		return nil, err
	}
	c, err = lookupCheckout(ctx, tx, msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	if c.machineID != machineID {
		return nil, refuse(connect.CodeAborted, "The machine of the checkout changed.")
	}
	var folderID, main, target string
	var mainPath bool
	err = tx.QueryRow(ctx, `
SELECT coalesce((
    SELECT f.id FROM repository_folders f
    WHERE f.repository_id = p.repository_id AND f.machine_id = $2
    ORDER BY (f.id = p.folder_id) DESC, f.id LIMIT 1
), ''), r.main_branch, coalesce(p.merge_target, ''),
    EXISTS (SELECT FROM repository_folders f WHERE f.machine_id = $2 AND f.resolved_path = $3)
FROM projects p JOIN repositories r ON r.id = p.repository_id
WHERE p.id = $1 AND NOT p.deleted`, c.projectID, c.machineID, c.path).Scan(&folderID, &main, &target, &mainPath)
	if err != nil {
		return nil, err
	}
	if msg.StudioSetup {
		var reviewed bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM repository_imports WHERE folder_id=$1 AND commit_id=$2 AND state='committed')`, folderID, msg.GetExpectedHead()).Scan(&reviewed); err != nil {
			return nil, err
		}
		if !mainPath || !reviewed || folderID != msg.GetCheckout().GetFolderId() || msg.GetUpstream().GetRef() != "refs/heads/"+msg.GetExpectedBranch() {
			return nil, readOnly()
		}
	} else if mainPath {
		return nil, readOnly()
	}
	state, err := s.admitRemote(ctx, tx, c, msg, main, target)
	if err != nil {
		return nil, err
	}
	if state == remotePending && !keep(c) {
		state = remoteBusy
	}
	id, err := store.NewID()
	if err != nil {
		return nil, err
	}
	var commandID *string
	if state == remotePending && msg.GetOperation() == remotePush {
		if s.remoteCommands == nil || folderID == "" {
			state = remoteUnsupported
		} else {
			command, err := s.remoteCommands.EnqueueCommand(ctx, tx, c.machineID, &linkv1.Command{
				Action: &linkv1.Command_PushCheckout{PushCheckout: &linkv1.PushCheckout{
					FolderId: folderID, ResolvedPath: c.path, Spec: remoteSpec(msg), OperationId: id,
				}},
			}, remotePushTTL)
			if err != nil {
				return nil, err
			}
			commandID = &command
		}
	}
	_, err = tx.Exec(ctx, `
INSERT INTO git_remote_operations (id, machine_id, folder_id, project_id, checkout_path, accepted_head, operation, state, command_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, id, c.machineID, folderID, c.projectID, c.path,
		msg.GetExpectedHead(), msg.GetOperation(), state, commandID)
	return []byte(id), err
}

func (s *Service) admitRemote(ctx context.Context, tx *store.Tx, c checkout, msg *webv1.OperateGitRemoteRequest, main, target string) (webv1.GitRemoteState, error) {
	if msg.GetUpstream() == nil {
		return remoteNoUpstream, nil
	}
	if msg.GetOperation() == remotePush {
		branch := strings.TrimPrefix(msg.GetUpstream().GetRef(), "refs/heads/")
		if !msg.StudioSetup && (branch == main || branch == target) {
			return remoteProtected, nil
		}
	}
	if msg.GetOperation() != remoteFetch && (c.agentState == "starting" || c.agentState == "working") {
		return remoteBusy, nil
	}
	if !s.machines.Online(c.machineID) {
		return 0, machinecalls.NotConnected()
	}
	if !s.supportsRemote(c.machineID) {
		return remoteUnsupported, nil
	}
	active, err := remoteActive(ctx, tx, c)
	if err != nil {
		return 0, err
	}
	if active {
		return remoteBusy, nil
	}
	return remotePending, nil
}

func (s *Service) supportsRemote(machineID string) bool {
	capabilities, ok := s.machines.(interface{ SupportsGitRemote(string, string) bool })
	return ok && capabilities.SupportsGitRemote(machineID, "")
}

func (s *Service) readRemote(ctx context.Context, id string) (remoteOperation, error) {
	op := remoteOperation{id: id}
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `
SELECT machine_id, folder_id, checkout_path, state, head, failure, dispatched FROM git_remote_operations WHERE id = $1`, id).
			Scan(&op.machineID, &op.folderID, &op.path, &op.state, &op.head, &op.failure, &op.dispatched)
	})
	return op, publicerr.OrUnreachable(err)
}

func (s *Service) callRemote(ctx context.Context, op remoteOperation, msg *webv1.OperateGitRemoteRequest) (*connect.Response[webv1.OperateGitRemoteResponse], error) {
	if _, active := s.remoteCalls.LoadOrStore(op.id, struct{}{}); active {
		return op.response(), nil
	}
	defer s.remoteCalls.Delete(op.id)

	// Another caller may have settled the operation after this caller read it.
	op, err := s.readRemote(ctx, op.id)
	if err != nil {
		return nil, err
	}
	if op.state != remotePending && op.state != remoteUnknown {
		return op.response(), nil
	}
	if !s.machines.Online(op.machineID) {
		return nil, machinecalls.NotConnected()
	}
	if !s.supportsRemote(op.machineID) {
		return nil, refuse(connect.CodeFailedPrecondition, "The machine does not support Git remote operations.")
	}
	reconcile := op.dispatched || op.state == remoteUnknown
	call := &linkv1.MachineCall{
		CheckoutPath: op.path,
		Kind: &linkv1.MachineCall_GitRemote{GitRemote: &linkv1.GitRemote{
			Operation: linkv1.GitRemoteOperation(msg.GetOperation()), Spec: remoteSpec(msg),
			FolderId: op.folderID, OperationId: op.id, ReconcileOnly: reconcile,
		}},
	}
	if !reconcile {
		// Commit the dispatch fence before crossing the transport. After a restart a replay checks
		// the previous effect without starting another write.
		err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE git_remote_operations SET dispatched = true WHERE id = $1`, op.id)
			return err
		})
		if err != nil {
			return nil, publicerr.OrUnreachable(err)
		}
		call.CallId, call.Changes = op.id, true
	}
	result, err := s.machines.Call(ctx, op.machineID, machinecalls.Request{Call: call})
	op.state, op.head = remoteUnknown, nil
	if err == nil {
		failure := result.Reply.GetError()
		state, head, valid := remoteReply(result.Reply.GetGitRemote())
		if valid && result.EndError == nil {
			op.state, op.head = state, head
			if state != remoteUnknown {
				op.failure = ""
			}
		} else if failure.GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_GIT_FAILED {
			op.state = remoteFailed
			op.failure = remoteFailure(op.state, failure.GetDetail())
		} else if !reconcile {
			op.state = remoteCallFailure(failure)
		}
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	err = s.store.Write(saveCtx, func(ctx context.Context, tx *store.Tx) error {
		return saveRemoteOutcome(ctx, tx, op.id, op.state, op.head, op.failure)
	})
	if err != nil {
		return nil, publicerr.OrUnreachable(err)
	}
	return op.response(), nil
}

func remoteReply(reply *linkv1.GitRemoteResult) (webv1.GitRemoteState, *string, bool) {
	state := webv1.GitRemoteState(reply.GetState())
	if state < remoteSucceeded || state > remoteUnsupported || reply.Head != nil && !objectName.MatchString(*reply.Head) {
		return remoteUnknown, nil, false
	}
	return state, reply.Head, true
}

func remoteCallFailure(failure *linkv1.CallError) webv1.GitRemoteState {
	switch failure.GetKind() {
	case linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED:
		return remoteChanged
	case linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY:
		return remoteDirty
	case linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY:
		return remoteBusy
	case linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED:
		return remoteUnsupported
	case linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE,
		linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY:
		return remoteFailed
	default:
		return remoteUnknown
	}
}

func remoteFailure(state webv1.GitRemoteState, detail string) string {
	if state == remoteSucceeded || state == remoteUpToDate || len(detail) > 512 ||
		!utf8.ValidString(detail) || strings.IndexFunc(detail, unicode.IsControl) >= 0 {
		return ""
	}
	return detail
}

func saveRemoteOutcome(ctx context.Context, tx *store.Tx, id string, state webv1.GitRemoteState, head *string, failure string) error {
	_, err := tx.Exec(ctx, `
UPDATE git_remote_operations SET state = $2, head = $3, failure = $4 WHERE id = $1 AND state IN (9, 12)`, id, state, head, failure)
	return err
}

// SettleRemotePush applies the first eligible result of the accepted queue command.
func SettleRemotePush(ctx context.Context, tx *store.Tx, result link.Settlement) error {
	push := result.Command.GetPushCheckout()
	id := push.GetOperationId()
	var acceptedHead string
	err := tx.QueryRow(ctx, `
SELECT accepted_head FROM git_remote_operations
WHERE id = $1 AND machine_id = $2 AND command_id = $3 AND state = 12 FOR UPDATE`, id, result.MachineID,
		result.Command.GetId()).Scan(&acceptedHead)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	state, head, valid := remoteReply(result.PushBranch.GetGitRemote())
	if !valid || (state == remoteSucceeded || state == remoteUpToDate) && result.PushBranch.GetLocalCommit() != acceptedHead {
		// A decline may also be a replay after the original attempt reached the remote.
		state, head = remoteUnknown, nil
	}
	if push.GetSpec().GetStudioSetup() && (state == remoteSucceeded || state == remoteUpToDate) {
		if _, err := tx.Exec(ctx, "UPDATE repository_imports SET state='ready' WHERE folder_id=$1 AND state='committed' AND commit_id=$2", push.GetFolderId(), acceptedHead); err != nil {
			return err
		}
	}
	return saveRemoteOutcome(ctx, tx, id, state, head, remoteFailure(state, result.PushBranch.GetFailure()))
}

// RemoteCredentialsScope authorizes credentials for the authenticated machine's active operation.
// Push credentials for an in-flight command are bound to its dispatched attempt.
func RemoteCredentialsScope(ctx context.Context, tx *store.Tx, machineID, folderID, id string) (projectID, commandID string, err error) {
	err = tx.QueryRow(ctx, `
SELECT g.project_id, CASE WHEN g.state = 12 THEN coalesce(g.command_id, '') ELSE '' END
FROM git_remote_operations g
JOIN projects p ON p.id = g.project_id AND NOT p.deleted
JOIN repository_folders f ON f.id = g.folder_id AND f.repository_id = p.repository_id AND f.machine_id = g.machine_id
WHERE g.id = $1 AND g.machine_id = $2 AND g.folder_id = $3 AND (
  g.state = 9 OR g.state = 12 AND (
    g.dispatched OR EXISTS (
      SELECT FROM link_commands c JOIN link_connections l ON l.machine_id = c.machine_id AND l.stream_id = c.sent_stream_id
      WHERE c.id = g.command_id AND c.machine_id = g.machine_id AND c.dispatched
        AND c.outcome IS NULL AND c.staged_outcome IS NULL AND c.expires_at > clock_timestamp()
    )
  )
)`, id, machineID, folderID).Scan(&projectID, &commandID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = refuse(connect.CodePermissionDenied, "The request does not name an active Git remote operation.")
	}
	return projectID, commandID, err
}
