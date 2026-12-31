// Package previews keeps the previews of projects and repositories and answers PreviewService,
// stage 2, part 9, sprint G. A preview is a command that a machine runs in a checkout. The server
// starts and stops it with commands, follows its state from the machine's reports, and passes the
// requests of a preview's frame to the machine as HttpExchange calls on its service stream.
package previews

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// commandLife is the lifetime of RunPreview and StopPreviewCommand.
const commandLife = 2 * time.Minute

// Commands stores a command for a machine in the caller's write, which holds the machine's lock.
// Link's state implements it.
type Commands interface {
	SupportsFoundPreviews(machineID string) bool
	EnqueueCommand(ctx context.Context, tx *store.Tx, machineID string, action *linkv1.Command, ttl time.Duration) (string, error)
}

// Machines sends machine calls. The hub of service streams implements it.
type Machines interface {
	Call(ctx context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error)
}

// Held locks a machine in the caller's write when it exists, and reports whether it is approved
// and connected.
type Held func(ctx context.Context, tx *store.Tx, machineID string) (bool, error)

// Parts registers the routes of a part with Link.
type Parts interface {
	RegisterPart(link.PartHooks) error
}

// Options are what the part needs of the server around it.
type Options struct {
	Store    *store.Store
	Sessions *auth.Sessions
	Follower *store.Follower
	// Shutdown ends every watch when it ends.
	Shutdown    context.Context
	Commands    Commands
	Held        Held
	Display     *display.Listener
	ImportSetup bool
}

// Service answers PreviewService.
type Service struct {
	lgtmv1connect.UnimplementedPreviewServiceHandler
	options Options
	// machines is set after the hub of service streams exists.
	machines Machines
}

// New creates the Previews part.
func New(options Options) *Service { return &Service{options: options} }

// SetMachines installs the hub that passes a frame's requests to its machine.
func (s *Service) SetMachines(machines Machines) { s.machines = machines }

// Register installs the settlement of RunPreview, the report of a preview's state and the removal
// of a machine.
func (s *Service) Register(parts Parts) error {
	return parts.RegisterPart(link.PartHooks{
		CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
			link.CommandRunPreview: s.settleRun,
		},
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportPreviewObserved: s.applyObserved,
		},
		StreamAdmitted: s.streamAdmitted,
		MachineRemoved: s.StopMachine,
	})
}

// The codes of the part's refusals.
func publicError(err error) error {
	var ce *connect.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ce):
		return ce
	case errors.Is(err, errInvalid), errors.Is(err, errName), errors.Is(err, errCommand), errors.Is(err, errPort):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, errNameTaken):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, errNoPreview), errors.Is(err, errNoPlace):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, errNotConnected):
		return connect.NewError(connect.CodeUnavailable, err)
	case errors.Is(err, errOfferChanged), errors.Is(err, errPreviewRole), errors.Is(err, errNoCheckout), errors.Is(err, errNotPermitted), errors.Is(err, errNotRunning), errors.Is(err, errStopFirst):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	return publicerr.OrUnreachable(err)
}

// write runs a changing call once. With a request key, the store keeps the call's receipt and a
// repeated key answers the stored reply. Without one, the call runs as it is.
func (s *Service) write(ctx context.Context, header http.Header, procedure string, request proto.Message,
	apply func(context.Context, *store.Tx) ([]byte, error)) ([]byte, error) {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) == 0 {
		var reply []byte
		err := s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			var err error
			reply, err = apply(ctx, tx)
			return err
		})
		return reply, err
	}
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

// requireConnected locks the machine and refuses one that is not approved and connected.
func (s *Service) requireConnected(ctx context.Context, tx *store.Tx, machineID string, launch bool) error {
	held, err := s.options.Held(ctx, tx, machineID)
	if err != nil {
		return err
	}
	if !held {
		return errNotConnected
	}
	return checkRoles(ctx, tx, machineID, launch)
}

var errPreviewRole = store.NewDomainError("Sharing requires Preview. A command also requires Agents.")

func checkRoles(ctx context.Context, q querier, machine string, launch bool) error {
	var agents, previews bool
	if err := q.QueryRow(ctx, "SELECT runs_agents, runs_previews FROM machines WHERE id=$1", machine).Scan(&agents, &previews); err != nil {
		return err
	}
	if !previews || launch && !agents {
		return errPreviewRole
	}
	return nil
}

// stopOnMachine locks the machine and stores StopPreviewCommand for it. A machine that was removed
// runs nothing, so no command is stored.
func (s *Service) stopOnMachine(ctx context.Context, tx *store.Tx, r record) error {
	if _, err := s.options.Held(ctx, tx, r.machineID); err != nil {
		return err
	}
	return s.enqueueStop(ctx, tx, r)
}

func (s *Service) enqueueStop(ctx context.Context, tx *store.Tx, r record) error {
	_, err := s.options.Commands.EnqueueCommand(ctx, tx, r.machineID, &linkv1.Command{
		Action: &linkv1.Command_StopPreview{StopPreview: &linkv1.StopPreviewCommand{PreviewId: r.id}},
	}, commandLife)
	if errors.Is(err, link.ErrUnknownMachine) {
		return nil
	}
	return err
}

// endFrames ends every open frame of a preview.
func (s *Service) endFrames(id string) {
	if s.options.Display != nil {
		s.options.Display.EndOwner(id)
	}
}

func validateDefinition(msg *lgtmv1.SavePreviewRequest) error {
	if !validText(msg.GetName(), maxNameBytes) {
		return errName
	}
	if msg.UseRunningSite && msg.Command != "" || !msg.UseRunningSite && !validText(msg.GetCommand(), maxCommandBytes) {
		return errCommand
	}
	if msg.GetPort() < 1 || msg.GetPort() > 65535 {
		return errPort
	}
	if msg.GetRunnerId() != "" && !validIdentifier(msg.GetRunnerId()) {
		return errInvalid
	}
	return nil
}

// SavePreview adds a preview or changes one. An active preview can only be renamed.
func (s *Service) SavePreview(ctx context.Context, req *connect.Request[lgtmv1.SavePreviewRequest]) (*connect.Response[lgtmv1.SavePreviewResponse], error) {
	msg := req.Msg
	if err := validateDefinition(msg); err != nil {
		return nil, publicError(err)
	}
	where := place{projectID: msg.GetProjectId(), repositoryID: msg.GetRepositoryId()}
	if msg.GetId() == "" && !where.valid() {
		return nil, publicError(errInvalid)
	}
	reply, err := s.write(ctx, req.Header(), lgtmv1connect.PreviewServiceSavePreviewProcedure, msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			r, err := s.save(ctx, tx, msg, where)
			if err != nil {
				return nil, err
			}
			view, err := readOne(ctx, tx, r.id)
			if err != nil {
				return nil, err
			}
			return proto.Marshal(&lgtmv1.SavePreviewResponse{Preview: view})
		})
	if err != nil {
		return nil, publicError(err)
	}
	var response lgtmv1.SavePreviewResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&response), nil
}

// withDefinition keeps the current machine when the request omits it. Only the machine's
// report can confirm that a requested stop has finished.
func (current record) withDefinition(next record) (record, error) {
	if next.machineID == "" {
		next.machineID = current.machineID
	}
	changed := next.command != current.command || next.port != current.port || next.machineID != current.machineID
	if changed && active(current.state) {
		return record{}, errStopFirst
	}
	current.name, current.command = next.name, next.command
	current.port, current.machineID = next.port, next.machineID
	return current, nil
}

// save stores a new or changed definition in the caller's write.
func (s *Service) save(ctx context.Context, tx *store.Tx, msg *lgtmv1.SavePreviewRequest, where place) (record, error) {
	next := record{name: msg.GetName(), command: msg.GetCommand(), port: int(msg.GetPort()), machineID: msg.GetRunnerId()}
	if msg.GetId() == "" {
		exists, err := placeExists(ctx, tx, where)
		if err != nil {
			return record{}, err
		}
		if !exists {
			return record{}, errNoPlace
		}
		if next.machineID == "" {
			if next.machineID, err = defaultMachine(ctx, tx, where); err != nil {
				return record{}, err
			}
		}
		if err := s.requireConnected(ctx, tx, next.machineID, next.command != ""); err != nil {
			return record{}, err
		}
		if next.id, err = store.NewID(); err != nil {
			return record{}, err
		}
		next.place = where
		if err := insertRecord(ctx, tx, next); err != nil {
			return record{}, err
		}
		return next, saved(tx, next)
	}

	current, err := publicRecord(ctx, tx, msg.GetId(), true)
	if err != nil {
		return record{}, err
	}
	next, err = current.withDefinition(next)
	next.reason = 0
	if err != nil {
		return record{}, err
	}
	if next.machineID != current.machineID || next.command != current.command {
		if err := s.requireConnected(ctx, tx, next.machineID, next.command != ""); err != nil {
			return record{}, err
		}
	}
	if err := updateDefinition(ctx, tx, next); err != nil {
		return record{}, err
	}
	return next, saved(tx, next)
}

// RemovePreview takes a preview away. It stops first when it runs.
func (s *Service) RemovePreview(ctx context.Context, req *connect.Request[lgtmv1.RemovePreviewRequest]) (*connect.Response[lgtmv1.RemovePreviewResponse], error) {
	id := req.Msg.GetId()
	_, err := s.write(ctx, req.Header(), lgtmv1connect.PreviewServiceRemovePreviewProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			r, err := publicRecord(ctx, tx, id, true)
			if err != nil {
				return nil, err
			}
			if active(r.state) {
				if err := s.stopOnMachine(ctx, tx, r); err != nil {
					return nil, err
				}
			}
			if _, err := tx.Exec(ctx, `DELETE FROM previews WHERE id = $1`, id); err != nil {
				return nil, err
			}
			return []byte{}, tx.Record(store.ChangeRef{Topic: topic, Scope: r.place.scope(), Key: id, Change: store.Removed})
		})
	if err != nil {
		return nil, publicError(err)
	}
	s.endFrames(id)
	return connect.NewResponse(&lgtmv1.RemovePreviewResponse{}), nil
}

// StartPreview shares a locally registered site or starts a command in a checked checkout.
func (s *Service) StartPreview(ctx context.Context, req *connect.Request[lgtmv1.StartPreviewRequest]) (*connect.Response[lgtmv1.StartPreviewResponse], error) {
	_, err := s.write(ctx, req.Header(), lgtmv1connect.PreviewServiceStartPreviewProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			// A launch of an agent takes the project before the preview, so this start does too.
			var ended bool
			err := tx.QueryRow(ctx, "SELECT archived OR deleted FROM projects WHERE id=(SELECT project_id FROM previews WHERE id=$1) FOR UPDATE", req.Msg.GetId()).Scan(&ended)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
			if ended {
				return nil, errNoCheckout
			}
			r, err := publicRecord(ctx, tx, req.Msg.GetId(), true)
			if err != nil {
				return nil, err
			}
			if active(r.state) {
				// Start is idempotent. It cannot take over an active launch.
				return []byte{}, checkNotRetiring(ctx, tx, r.id)
			}
			if err := s.requireConnected(ctx, tx, r.machineID, r.command != ""); err != nil {
				return nil, err
			}
			if r.command == "" {
				return []byte{}, s.enqueuePreview(ctx, tx, r, "", nil, "", importscope.PreviewScope{})
			}
			path, scope, err := s.restartCheckout(ctx, tx, r)
			if err != nil {
				return nil, err
			}
			// The preview names its folder, which the machine checks before the command starts
			// (issue 1718).
			target, err := foldertarget.ForPath(ctx, tx, r.machineID, path)
			if err != nil {
				return nil, err
			}
			// Only a permitted import component has an import assignment and source commit.
			var source string
			if scope.Folder != "" {
				if target.GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE {
					return nil, errNoCheckout
				}
				id, err := store.NewID()
				if err != nil {
					return nil, err
				}
				if source, err = sourceCommit(ctx, tx, r.place.projectID); err != nil {
					return nil, err
				}
				if _, err = tx.Exec(ctx, `UPDATE import_preview_launches SET launch_id=$1,source_commit=$3,team_cleanup_at=NULL,
 superseded=false,owner_started=true,team_retiring=false WHERE preview_id=$2`, id, r.id, source); err != nil {
					return nil, err
				}
			}

			return []byte{}, s.enqueuePreview(ctx, tx, r, path, target, source, scope)
		})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.StartPreviewResponse{}), nil
}

func (s *Service) enqueuePreview(ctx context.Context, tx *store.Tx, r record, path string, target *linkv1.FolderTarget, source string, scope importscope.PreviewScope) error {
	if _, err := s.options.Commands.EnqueueCommand(ctx, tx, r.machineID, &linkv1.Command{
		Action: &linkv1.Command_RunPreview{RunPreview: &linkv1.RunPreview{
			FoundScript: r.foundScript, UseRunningSite: r.command == "", PreparePackages: scope.Prepare, ComponentPath: scope.Folder, WorkspaceLockfiles: scope.Lockfiles, PackageManifests: scope.Manifests,
			PreviewId: r.id, CheckoutPath: path, Command: r.command, Port: uint32(r.port), FolderTarget: target, SourceCommit: source,
		}},
	}, commandLife); err != nil {
		return err
	}
	return setState(ctx, tx, r, stateStarting, "", 0, true)
}

// StopPreview asks the machine to stop sharing. The machine reports when the share ends.
func (s *Service) StopPreview(ctx context.Context, req *connect.Request[lgtmv1.StopPreviewRequest]) (*connect.Response[lgtmv1.StopPreviewResponse], error) {
	id := req.Msg.GetId()
	_, err := s.write(ctx, req.Header(), lgtmv1connect.PreviewServiceStopPreviewProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			r, err := publicRecord(ctx, tx, id, true)
			if err != nil {
				return nil, err
			}
			if active(r.state) {
				return []byte{}, s.stopOnMachine(ctx, tx, r)
			}
			if r.state == stateStopped {
				return []byte{}, nil
			}
			return []byte{}, setState(ctx, tx, r, stateStopped, "", 0, false)
		})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.StopPreviewResponse{}), nil
}

// OpenPreview gives a frame of a running preview on a display port of its own.
func (s *Service) OpenPreview(ctx context.Context, req *connect.Request[lgtmv1.OpenPreviewRequest]) (*connect.Response[lgtmv1.OpenPreviewResponse], error) {
	id := req.Msg.GetId()
	var r record
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		r, err = publicRecord(ctx, tx, id, false)
		if err != nil {
			return err
		}
		return checkRoles(ctx, tx, r.machineID, r.command != "")
	})
	if err != nil {
		return nil, publicError(err)
	}
	if r.state != stateRunning {
		return nil, publicError(errNotRunning)
	}
	if s.options.Display == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("The server has no display ports."))
	}
	var frame display.Frame
	if req.Msg.FrameId != "" {
		var ok bool
		frame, ok = s.options.Display.RenewPreview(ctx, req.Msg.FrameId, id)
		if !ok {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("The preview frame has ended."))
		}
	} else {
		frame, err = s.options.Display.Open(ctx, display.Spec{
			Kind: display.KindPreview, OwnTab: req.Msg.OwnTab, ExternalBrowser: req.Msg.ExternalBrowser,
			Owner: id, Handler: s.proxy(id),
		})
		if err != nil {
			return nil, publicError(err)
		}
	}
	// A sweep that acquired the row before this frame was registered may
	// already have sent its stop. Every later sweep sees the registered frame.
	if err = s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		locked, err := publicRecord(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if locked.state != stateRunning {
			return errNotRunning
		}
		return checkNotRetiring(ctx, tx, id)
	}); err != nil {
		// A transient error must not close the port of an existing viewer.
		if req.Msg.FrameId == "" || errors.Is(err, errNotRunning) || errors.Is(err, errNoPreview) {
			s.options.Display.Release(frame.ID)
		}
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.OpenPreviewResponse{Frame: &lgtmv1.PreviewFrame{
		Id: frame.ID, Url: frame.URL, RelayPath: frame.RelayPath, ExpiresAt: timestamppb.New(frame.ExpiresAt),
	}}), nil
}

// ReleasePreview ends one frame of a preview. A frame that already ended is not an error.
func (s *Service) ReleasePreview(ctx context.Context, req *connect.Request[lgtmv1.ReleasePreviewRequest]) (*connect.Response[lgtmv1.ReleasePreviewResponse], error) {
	if !validIdentifier(req.Msg.GetId()) {
		return nil, publicError(errInvalid)
	}
	if s.options.Display != nil {
		s.options.Display.ReleasePreview(ctx, req.Msg.GetId())
	}
	return connect.NewResponse(&lgtmv1.ReleasePreviewResponse{}), nil
}

var errWatchStopping = errors.New("The server is stopping.")

// WatchPreviews sends the previews of one place, followed by individual changes.
func (s *Service) WatchPreviews(ctx context.Context, req *connect.Request[lgtmv1.WatchPreviewsRequest], stream *connect.ServerStream[lgtmv1.WatchPreviewsResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	where := place{projectID: req.Msg.GetProjectId(), repositoryID: req.Msg.GetRepositoryId()}
	if !where.valid() {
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
	source := watch.Source[*lgtmv1.Preview]{
		Topic: topic,
		Scope: where.scope(),
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.options.Sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.Preview, error) {
			exists, err := placeExists(ctx, tx, where)
			if err != nil {
				return nil, err
			}
			if !exists {
				return nil, errNoPlace
			}
			return readList(ctx, tx, where)
		},
		Load: func(ctx context.Context, tx *store.ReadTx, id string) (*lgtmv1.Preview, bool, error) {
			preview, err := readOne(ctx, tx, id)
			if errors.Is(err, errNoPreview) {
				return nil, false, nil
			}
			return preview, err == nil, err
		},
	}
	sentSnapshot := false
	err := watch.Serve(ctx, s.options.Store, s.options.Follower, source, func(ctx context.Context, message watch.Message[*lgtmv1.Preview]) error {
		response := &lgtmv1.WatchPreviewsResponse{
			Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)},
		}
		switch {
		case message.Snapshot != nil:
			response.Change = &lgtmv1.WatchPreviewsResponse_All{All: &lgtmv1.PreviewList{Previews: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &lgtmv1.WatchPreviewsResponse_Saved{Saved: *message.Saved}
		case message.RemovedKey != "":
			response.Change = &lgtmv1.WatchPreviewsResponse_RemovedId{RemovedId: message.RemovedKey}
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
	case errors.Is(err, errNoPlace):
		return connect.NewError(connect.CodeNotFound, errNoPlace)
	default:
		return publicerr.OrUnreachable(err)
	}
}

// settleRun marks a preview failed when the machine did not take its RunPreview. A start that the
// machine took is followed by its reports.
func (s *Service) settleRun(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	run := settlement.Command.GetRunPreview()
	if run == nil || settlement.Outcome == link.OutcomeDone {
		return nil
	}
	r, err := readRecord(ctx, tx, run.GetPreviewId(), true)
	if errors.Is(err, errNoPreview) || errors.Is(err, errInvalid) {
		return nil
	}
	if err != nil {
		return err
	}
	if r.machineID != settlement.MachineID || r.state != stateStarting {
		return nil
	}
	reason := lgtmv1.PreviewFailureReason_PREVIEW_FAILURE_REASON_START
	if settlement.RunnerTooOld && (run.PreparePackages || run.FoundScript != nil) {
		reason = lgtmv1.PreviewFailureReason_PREVIEW_FAILURE_REASON_RUNNER_UPDATE
		return setState(ctx, tx, r, stateFailed, failureSentence(reason, r.port), reason, false)
	}
	switch settlement.Outcome {
	case link.OutcomeRemoved, link.OutcomeInterrupted:
		reason = lgtmv1.PreviewFailureReason_PREVIEW_FAILURE_REASON_DISCONNECTED
	case link.OutcomeUnsupported:
		reason = lgtmv1.PreviewFailureReason_PREVIEW_FAILURE_REASON_UNAVAILABLE
	}
	return setState(ctx, tx, r, stateFailed, sentenceNotStarted, reason, false)
}

// applyObserved stores the state that the machine reports for one of its previews. A stopped or
// failed preview ends its frames.
func (s *Service) applyObserved(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	report := event.GetPreviewObserved()
	r, err := readRecord(ctx, tx, report.GetPreviewId(), true)
	if errors.Is(err, errNoPreview) || errors.Is(err, errInvalid) {
		// A removed preview, or one that the machine does not hold, is not followed.
		return nil
	}
	if err != nil {
		return err
	}
	// Link delivers reports in event-number order. After a stop, only StartPreview can
	// begin another run. The machine's clock cannot be compared with the server's.
	if r.machineID != machineID || r.state == stateStopped {
		return nil
	}
	state := reportedState(report.GetState())
	failure := ""
	if state == stateFailed {
		failure = clip(report.GetError(), link.PreviewErrorLimit)
	}
	if state == r.state && failure == r.error && (state != stateFailed || report.FailureReason == r.reason) {
		return nil
	}
	if !active(state) && s.options.Display != nil {
		// Closing a frame's port is local and quick, and it waits for no write.
		tx.AfterCommit(func() { s.endFrames(r.id) })
	}
	return setState(ctx, tx, r, state, failure, report.FailureReason, false)
}

// StopProject asks the machines to stop the previews of a project whose import ended, or that was
// archived or deleted. Each preview is stopped once its machine reports it.
func (s *Service) StopProject(ctx context.Context, tx *store.Tx, projectID string) error {
	stopping, err := activePreviews(ctx, tx, "v.project_id = $1", projectID)
	if err != nil {
		return err
	}
	for _, id := range stopping {
		// The launch served the session that ended, so its stop blocks no later session.
		if _, err := tx.Exec(ctx, "UPDATE import_preview_launches SET superseded = true WHERE preview_id = $1", id); err != nil {
			return err
		}
	}
	return s.stopAll(ctx, tx, stopping)
}

// streamAdmitted repeats outstanding stops, including a retirement that
// started before a sprint reopened. An owner restart clears team_retiring.
func (s *Service) streamAdmitted(ctx context.Context, tx *store.Tx, admission link.Admission) error {
	if !admission.Ready {
		return nil
	}
	left, err := activePreviews(ctx, tx, `v.machine_id = $1 AND EXISTS (SELECT 1 FROM projects p WHERE p.id = v.project_id
    AND (p.archived OR p.deleted OR EXISTS (SELECT 1 FROM import_preview_launches b
        WHERE b.preview_id = v.id AND (b.team_retiring OR p.kind = 'import' AND p.import_status <> 1))))`, admission.MachineID)
	if err != nil {
		return err
	}
	return s.stopAll(ctx, tx, left)
}

// activePreviews reads the previews that may run, in the order in which stopAll locks their machines.
func activePreviews(ctx context.Context, tx *store.Tx, where string, arg string) ([]string, error) {
	rows, err := tx.Query(ctx, `
SELECT v.id FROM previews v WHERE v.state IN ('starting', 'running') AND `+where+` ORDER BY v.machine_id, v.id`, arg)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *Service) stopAll(ctx context.Context, tx *store.Tx, ids []string) error {
	for _, id := range ids {
		r, err := readRecord(ctx, tx, id, false)
		if err != nil {
			return err
		}
		if err := s.stopOnMachine(ctx, tx, r); err != nil {
			return err
		}
	}
	return nil
}

// StopMachine retires the grants of a removed machine or withdrawn Preview role.
func (s *Service) StopMachine(ctx context.Context, tx *store.Tx, machineID string) error {
	rows, err := tx.Query(ctx, `
UPDATE previews SET state = 'stopped', error = '' WHERE machine_id = $1 AND state IN ('starting', 'running')
RETURNING id, coalesce(project_id, ''), coalesce(repository_id, '')`, machineID)
	if err != nil {
		return err
	}
	var changed []record
	for rows.Next() {
		var r record
		if err := rows.Scan(&r.id, &r.place.projectID, &r.place.repositoryID); err != nil {
			rows.Close()
			return err
		}
		changed = append(changed, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range changed {
		if err := tx.QueryRow(ctx, `UPDATE import_preview_launches SET failure_reason=$1 WHERE preview_id=$2 RETURNING builder_assignment IS NOT NULL`, int32(lgtmv1.PreviewFailureReason_PREVIEW_FAILURE_REASON_DISCONNECTED), r.id).Scan(&r.private); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := saved(tx, r); err != nil {
			return err
		}
		tx.AfterCommit(func() { s.endFrames(r.id) })
	}
	return nil
}
