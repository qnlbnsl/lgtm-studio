package mockups

import (
	"context"
	"errors"
	"path"
	"strings"
	"sync"

	"connectrpc.com/connect"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

type roomHub interface {
	Open(context.Context, string, *link.MachineCall) (*machinecalls.Long, *link.CallReply, error)
}

type designJoin struct {
	ctx    context.Context
	end    context.CancelCauseFunc
	owner  auth.Verifier
	permit watch.Permit
	call   *machinecalls.Long
	mu     sync.Mutex
	taken  uint64
}

var (
	roomEnded       = connect.NewError(connect.CodeNotFound, errors.New("The drawing closed."))
	roomDenied      = connect.NewError(connect.CodeUnauthenticated, errors.New("The session ended."))
	roomUnsupported = connect.NewError(connect.CodeUnimplemented, errors.New("Live drawing is unavailable."))
)

// Subscribe before resolving the file. An editor cannot keep writing through a
// change of checkout, including loss of the repository agent's working copy.
func (s *Service) watchDrawing(ctx context.Context, end context.CancelCauseFunc, t target) (editorFile, error) {
	sub, err := s.options.Follower.Subscribe(ctx)
	if err != nil {
		return editorFile{}, err
	}
	var file editorFile
	head, err := s.options.Store.Snapshot(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		file, err = resolveEditorFile(ctx, tx, t)
		return err
	})
	// Only the file editor can open the exact recorded revision without a writer.
	if err == nil && (file.writer.checkout == "" || !strings.EqualFold(path.Ext(file.name), ".fig")) {
		err = roomUnsupported
	}
	if err == nil {
		err = sub.Start(head)
	}
	if err != nil {
		sub.Close()
		return file, err
	}
	machine := file.writer.machine
	go func() {
		defer sub.Close()
		defer end(machinecalls.NotConnected())
		for {
			row, err := sub.Next()
			if err != nil {
				return
			}
			switch row.Topic {
			case "machines":
				// Dispatch checked this role on entry. It can change while
				// the service stream stays connected for other roles.
				if row.Key != machine {
					break
				}
				if err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
					m, err := machines.NewRegistry().Get(ctx, tx, machine)
					if err != nil || m.Approval != machines.ApprovalApproved || !m.RunsAgents {
						return machinecalls.NotConnected()
					}
					return nil
				}); err != nil {
					return
				}
			case mockTopic, designTopic, "projects", "repositories", "agents", "repository_folders":
				if (row.Topic == mockTopic || row.Topic == designTopic) && row.Key != t.key() {
					break
				}
				if row.Topic == "agents" && row.Key != file.writer.agent {
					break
				}
				if err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
					current, err := resolveEditorFile(ctx, tx, t)
					if err != nil {
						return err
					}
					if current.owner(t) != file.owner(t) {
						return errChanged
					}
					return nil
				}); err != nil {
					end(publicError(err))
					return
				}
			}
			if sub.Ack(row.Position) != nil {
				return
			}
		}
	}()
	return file, nil
}

func roomAuthorization(err error) error {
	if errors.Is(err, auth.ErrNoSession) {
		return roomDenied
	}
	return publicError(err)
}

func roomFailure(f *link.CallError) error {
	switch f.GetKind() {
	case link.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, link.CallErrorKind_CALL_ERROR_KIND_OUTSIDE:
		return roomEnded
	case link.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE:
		// The shared stream carries the code, but no response headers.
		return connect.NewError(connect.CodeOutOfRange, errors.New("The drawing is too large."))
	case link.CallErrorKind_CALL_ERROR_KIND_BUSY:
		return connect.NewError(connect.CodeResourceExhausted, errors.New("The drawing is full."))
	case link.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED:
		return roomUnsupported
	default:
		return machinecalls.NotConnected()
	}
}

func (s *Service) OpenDesignRoom(ctx context.Context, req *connect.Request[web.OpenDesignRoomRequest], stream *connect.ServerStream[web.OpenDesignRoomResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	owner, ok := api.SessionVerifier(ctx)
	if !ok || s.options.Sessions == nil {
		return roomDenied
	}
	t, err := newTarget(req.Msg.ProjectId, req.Msg.RepositoryId)
	if err != nil {
		return publicError(err)
	}
	ctx, end := context.WithCancelCause(ctx)
	defer end(nil)
	if s.options.Shutdown != nil {
		stop := context.AfterFunc(s.options.Shutdown, func() { end(errStopping) })
		defer stop()
	}
	if s.options.Follower == nil {
		return publicError(store.ErrFeedUnavailable)
	}
	permit, err := s.options.Sessions.StreamPermit(ctx, owner)
	if err != nil {
		return roomAuthorization(err)
	}
	if err := s.options.Sessions.WatchFrame(ctx, ctx, s.options.Follower, owner, func() { end(roomDenied) }); err != nil {
		return roomAuthorization(err)
	}
	file, err := s.watchDrawing(ctx, end, t)
	if errors.Is(err, errNoDesign) {
		return roomEnded
	}
	if err != nil {
		return publicError(err)
	}
	p := file.writer
	hub, ok := s.options.Machines.(roomHub)
	if !ok {
		return machinecalls.NotConnected()
	}
	id, err := store.NewID()
	if err != nil {
		return publicError(err)
	}
	if permit.Admit() != nil {
		return roomDenied
	}
	call, reply, err := hub.Open(ctx, p.machine, &link.MachineCall{CheckoutPath: p.checkout,
		Kind: &link.MachineCall_JoinDesignRoom{JoinDesignRoom: &link.JoinDesignRoom{Path: file.name, MemberId: id}}})
	if err != nil {
		return publicError(err)
	}
	if call == nil {
		return roomFailure(reply.GetError())
	}
	defer call.Close()
	stop := call.OnDisconnect(func() { end(machinecalls.NotConnected()) })
	defer stop()
	if reply.GetJoinDesignRoom() == nil {
		return publicError(errMachineReply)
	}
	j := &designJoin{ctx: ctx, end: end, owner: owner, permit: permit, call: call}
	s.joins.Store(id, j)
	defer s.joins.Delete(id)
	send := func(msg *web.OpenDesignRoomResponse) error {
		if permit.Admit() != nil {
			return roomDenied
		}
		return transport.Send(ctx, func() error { return stream.Send(msg) })
	}
	err = send(&web.OpenDesignRoomResponse{Change: &web.OpenDesignRoomResponse_JoinId{JoinId: id}})
	var offset uint64
	for err == nil && ctx.Err() == nil {
		var piece machinecalls.Piece
		piece, err = call.Next(ctx)
		if err != nil {
			break
		}
		if piece.End {
			if piece.EndError != nil {
				return roomFailure(piece.EndError)
			}
			return nil
		}
		if piece.Offset != offset {
			return publicError(errMachineReply)
		}
		offset += uint64(len(piece.Data))
		err = send(&web.OpenDesignRoomResponse{Change: &web.OpenDesignRoomResponse_Data{Data: piece.Data}})
	}
	if cause := context.Cause(ctx); cause != nil {
		return publicError(cause)
	}
	return publicError(err)
}

func (s *Service) SendDesignRoom(ctx context.Context, req *connect.Request[web.SendDesignRoomRequest]) (*connect.Response[web.SendDesignRoomResponse], error) {
	msg := req.Msg
	if msg.Sequence == 0 || len(msg.Data) == 0 || len(msg.Data) > 256<<10 {
		return nil, publicError(errInvalid)
	}
	owner, ok := api.SessionVerifier(ctx)
	if !ok {
		return nil, roomDenied
	}
	value, ok := s.joins.Load(msg.JoinId)
	if !ok {
		return nil, roomEnded
	}
	j := value.(*designJoin)
	if j.owner != owner {
		return nil, roomEnded
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.ctx.Err() != nil || j.permit.Admit() != nil {
		return nil, roomEnded
	}
	if msg.Sequence > j.taken+1 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("Part of the drawing is missing."))
	}
	if msg.Sequence > j.taken {
		write, cancel := context.WithCancel(j.ctx)
		defer cancel()
		stop := context.AfterFunc(ctx, cancel)
		defer stop()
		if err := j.call.Write(write, msg.Data); err != nil {
			// A partial piece cannot be replayed into this byte stream.
			j.end(machinecalls.NotConnected())
			return nil, roomEnded
		}
		j.taken = msg.Sequence
	}
	return connect.NewResponse(&web.SendDesignRoomResponse{}), nil
}
