// Package terminals answers TerminalService: the terminals that the owner opens on machines, stage
// 2, part 9, sprint C, in docs/specs/2026-12-02-rest-of-the-website-design.md, "Terminals".
//
// The server stores a terminal's name, place, machine and state, and nothing that was typed or
// shown. Each open terminal has a long call on its machine's service stream: the machine sends the
// shell's output as bytes with offsets, and the server sends the page's input. The server keeps the
// latest 64 KiB of output in memory for the pages that attach, as the machine does. After a new
// service stream, the server attaches each open terminal of the machine again from the offset it
// has. One page holds the input, a terminal without a page ends after five minutes, and terminals
// are off until the owner turns them on in Settings.
package terminals

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

// Limits holds the time limits that a test may shorten. A zero field means the production value.
type Limits struct {
	// Idle is how long a terminal without a page lives (production five minutes, as the mock's
	// "Disconnected shells stay available for five minutes" says).
	Idle time.Duration
	// Ended is how long an ended terminal stays in the list (production ten minutes).
	Ended time.Duration
	// InputOrder is how long a page's input waits for its earlier input (production two seconds).
	InputOrder time.Duration
}

func (l Limits) withDefaults() Limits {
	if l.Idle <= 0 {
		l.Idle = 5 * time.Minute
	}
	if l.Ended <= 0 {
		l.Ended = 10 * time.Minute
	}
	if l.InputOrder <= 0 {
		l.InputOrder = 2 * time.Second
	}
	return l
}

// The fixed sentences of the part.
const (
	sentenceOff         = "Terminals are turned off in Settings."
	sentenceNotHolder   = "Another page holds this terminal."
	sentenceNotFound    = "The terminal was not found."
	sentenceEnded       = "The terminal ended."
	sentenceTooMany     = "The machine runs 8 terminals already."
	sentenceName        = "The name of a terminal is 1 to 64 bytes of text."
	sentenceSize        = "A terminal has 10 to 500 columns and 5 to 300 rows."
	sentenceInput       = "The input of one call is 1 to 4,096 bytes."
	sentenceNotAttached = "The page is not attached to this terminal."
	sentenceOutOfOrder  = "The input arrived out of order."
	sentenceInvalid     = "The request is not valid."
	sentenceNoPlace     = "The place of the terminal was not found."
	sentenceNoCheckout  = "The checkout was not found."
	sentenceMachine     = "The machine could not run the terminal call."
	sentenceStopping    = "The server is stopping."
	sentenceSignIn      = "Sign in to continue."
)

// The domain errors of a write, mapped to codes by publicError.
var (
	errInvalid    = store.NewDomainError(sentenceInvalid)
	errNoPlace    = store.NewDomainError(sentenceNoPlace)
	errNoCheckout = store.NewDomainError(sentenceNoCheckout)
	errTooMany    = store.NewDomainError(sentenceTooMany)
	errNotFound   = store.NewDomainError(sentenceNotFound)
	errEnded      = store.NewDomainError(sentenceEnded)
	errName       = store.NewDomainError(sentenceName)
)

// The limits of a request.
const (
	minCols, maxCols = 10, 500
	minRows, maxRows = 5, 300
	maxInputBytes    = 4096
)

// sessionCheck is how often an attachment checks that its session still holds.
const sessionCheck = 30 * time.Second

// Service answers TerminalService and holds the open terminals.
type Service struct {
	lgtmv1connect.UnimplementedTerminalServiceHandler
	store    *store.Store
	hub      *machinecalls.Hub
	follower *store.Follower
	sessions *auth.Sessions
	limits   Limits

	// life ends every pump, attachment and watch when the server stops.
	life   context.Context
	cancel context.CancelFunc

	mu    sync.Mutex
	lives map[string]*live
	// workers are the pumps and closes that run beside the calls.
	workers sync.WaitGroup
}

// New creates the Terminals part. The follower serves the watch and the switch; everything of the
// part ends when shutdown ends. Run starts its work.
func New(s *store.Store, hub *machinecalls.Hub, follower *store.Follower, sessions *auth.Sessions, shutdown context.Context, limits Limits) *Service {
	life, cancel := context.WithCancel(shutdown)
	return &Service{
		store: s, hub: hub, follower: follower, sessions: sessions, limits: limits.withDefaults(),
		life: life, cancel: cancel, lives: make(map[string]*live),
	}
}

// Run attaches every open terminal again after a start of the server, follows the switch in
// Settings, and removes ended terminals from the list after their time. It returns when ctx or the
// part's life ends.
func (s *Service) Run(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.life, cancel)
	defer stop()
	s.reload(ctx)
	s.workers.Go(func() { s.followSwitch(ctx) })
	s.workers.Go(func() { s.followAgentTerminals(ctx) })
	s.sweep(ctx)
	// The end of Run ends the part: its pumps leave the machines' shells running.
	s.cancel()
	s.workers.Wait()
}

// stop ends the part, as the end of the server does.
func (s *Service) stop() { s.cancel() }

// reload takes up every terminal that was open when the server stopped. One that was still
// starting may have a shell on its machine, so the server closes it.
func (s *Service) reload(ctx context.Context) {
	var records []record
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM terminals WHERE state = 'starting'`)
		if err != nil {
			return err
		}
		starting, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, id := range starting {
			if _, err := setState(ctx, tx, id, stateClosing, nil); err != nil {
				return err
			}
		}
		rows, err = tx.Query(ctx, `SELECT `+recordColumns+` FROM terminals WHERE state IN ('open', 'closing')`)
		if err != nil {
			return err
		}
		records, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (record, error) { return scanRecord(row) })
		return err
	})
	if err != nil {
		return
	}
	for _, r := range records {
		if t, fresh := s.adopt(r); fresh {
			s.workers.Go(func() { t.pump(s.life, nil) })
		}
	}
}

// adopt returns the live terminal of a record, and makes one when the server holds none.
func (s *Service) adopt(r record) (*live, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.lives[r.id]; t != nil {
		return t, false
	}
	t := newLive(s, r)
	s.lives[r.id] = t
	return t, true
}

func (s *Service) lookup(id string) *live {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lives[id]
}

// forget drops an ended terminal from memory. Its pages keep their own reference until they leave.
func (s *Service) forget(t *live) {
	s.mu.Lock()
	if s.lives[t.id] == t {
		delete(s.lives, t.id)
	}
	s.mu.Unlock()
}

// liveTerminal returns the live terminal of an identifier, or the refusal for one that is unknown
// or ended.
func (s *Service) liveTerminal(ctx context.Context, id string) (*live, error) {
	if !validIdentifier(id) {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	if t := s.lookup(id); t != nil {
		return t, nil
	}
	var r record
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		r, err = readRecord(ctx, tx, id)
		return err
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, refuse(connect.CodeNotFound, sentenceNotFound)
	case err != nil:
		return nil, publicerr.OrUnreachable(err)
	case r.state == stateStarting:
		return nil, refuse(connect.CodeNotFound, sentenceNotFound)
	case r.state != stateOpen:
		return nil, refuse(connect.CodeFailedPrecondition, sentenceEnded)
	}
	// An open terminal that this process does not hold yet, before reload took it up.
	t, fresh := s.adopt(r)
	if fresh {
		s.workers.Go(func() { t.pump(s.life, nil) })
	}
	return t, nil
}

// followSwitch follows the switch in Settings. Turning terminals off closes every terminal; the
// first reading after a start does the same when they are off.
func (s *Service) followSwitch(ctx context.Context) {
	if s.follower == nil {
		return
	}
	read := func(ctx context.Context, tx *store.ReadTx) (bool, error) {
		values, err := settings.Read(ctx, tx)
		if err != nil {
			return false, err
		}
		return values.GetTerminalsEnabled(), nil
	}
	source := watch.Source[bool]{
		// The Settings part records its one record under this topic and key.
		Topic:     "service_settings",
		Authorize: func(context.Context, *store.ReadTx) error { return nil },
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]bool, error) {
			on, err := read(ctx, tx)
			return []bool{on}, err
		},
		Load: func(ctx context.Context, tx *store.ReadTx, _ string) (bool, bool, error) {
			on, err := read(ctx, tx)
			return on, err == nil, err
		},
	}
	for ctx.Err() == nil {
		_ = watch.Serve(ctx, s.store, s.follower, source, func(ctx context.Context, message watch.Message[bool]) error {
			on := true
			switch {
			case message.Snapshot != nil && len(message.Snapshot.Records) == 1:
				on = message.Snapshot.Records[0]
			case message.Saved != nil:
				on = *message.Saved
			}
			if !on {
				s.closeAll(ctx)
			}
			return nil
		})
		select {
		case <-ctx.Done():
		case <-time.After(retryWait):
		}
	}
}

// closeAll closes every terminal that has not ended, while terminals are off. The switch is read again
// with the terminals: the owner can turn them on after the reading that called for the end, and a
// terminal that opened since then stays.
func (s *Service) closeAll(ctx context.Context) {
	var ids []string
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		values, err := settings.Read(ctx, tx)
		if err != nil || values.GetTerminalsEnabled() {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id FROM terminals WHERE state IN ('open', 'starting') AND agent_id IS NULL`)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		return
	}
	for _, id := range ids {
		if t := s.lookup(id); t != nil {
			s.workers.Go(func() {
				closeCtx, cancel := context.WithTimeout(s.life, 30*time.Second)
				defer cancel()
				_ = t.close(closeCtx)
			})
		}
	}
}

// sweep removes ended terminals from the list after their time.
func (s *Service) sweep(ctx context.Context) {
	interval := min(s.limits.Ended/2, time.Minute)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		_ = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			rows, err := tx.Query(ctx, `DELETE FROM terminals WHERE state = 'ended' AND ended_at < now() - $1::interval RETURNING id`,
				s.limits.Ended.String())
			if err != nil {
				return err
			}
			ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			for _, id := range ids {
				if err := tx.Record(store.ChangeRef{Topic: topic, Key: id, Change: store.Removed}); err != nil {
					return err
				}
			}
			return nil
		})
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// WatchTerminals sends every terminal, then each change.
func (s *Service) WatchTerminals(ctx context.Context, _ *connect.Request[lgtmv1.WatchTerminalsRequest], stream *connect.ServerStream[lgtmv1.WatchTerminalsResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	verifier, ok := api.SessionVerifier(ctx)
	if !ok || s.sessions == nil {
		return watchError(watch.ErrWatchUnauthorized, false)
	}
	if s.life.Err() != nil {
		return watchError(errStopping, false)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stop := context.AfterFunc(s.life, func() { cancel(errStopping) })
	defer stop()
	if s.follower == nil {
		return watchError(store.ErrFeedUnavailable, false)
	}
	source := watch.Source[*lgtmv1.Terminal]{
		Topic: topic, RefreshKey: refreshKey,
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*lgtmv1.Terminal, error) {
			records, err := listed(ctx, tx)
			if err != nil {
				return nil, err
			}
			views := make([]*lgtmv1.Terminal, len(records))
			for i, r := range records {
				views[i] = s.terminalView(r)
			}
			return views, nil
		},
		Load: func(ctx context.Context, tx *store.ReadTx, key string) (*lgtmv1.Terminal, bool, error) {
			r, err := readRecord(ctx, tx, key)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && r.state == stateStarting {
				return nil, false, nil
			}
			if err != nil {
				return nil, false, err
			}
			return s.terminalView(r), true, nil
		},
	}
	sentSnapshot := false
	err := watch.Serve(ctx, s.store, s.follower, source, func(ctx context.Context, message watch.Message[*lgtmv1.Terminal]) error {
		response := &lgtmv1.WatchTerminalsResponse{Position: &lgtmv1.FeedPosition{Value: uint64(message.Position)}}
		switch {
		case message.Snapshot != nil:
			response.Change = &lgtmv1.WatchTerminalsResponse_All{All: &lgtmv1.TerminalList{Terminals: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &lgtmv1.WatchTerminalsResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &lgtmv1.WatchTerminalsResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		err := transport.Send(ctx, func() error { return stream.Send(response) })
		if err == nil && message.Snapshot != nil {
			sentSnapshot = true
		}
		return err
	})
	return watchError(err, sentSnapshot)
}

// OpenTerminal opens a terminal in its place. The request key's receipt holds the terminal's
// identifier, so a repeated request returns the same terminal.
func (s *Service) OpenTerminal(ctx context.Context, req *connect.Request[lgtmv1.OpenTerminalRequest]) (*connect.Response[lgtmv1.OpenTerminalResponse], error) {
	msg := req.Msg
	name := strings.TrimSpace(msg.GetName())
	if name != "" && !validName(name) {
		return nil, refuse(connect.CodeInvalidArgument, sentenceName)
	}
	if !validSize(msg.GetCols(), msg.GetRows()) {
		return nil, refuse(connect.CodeInvalidArgument, sentenceSize)
	}
	receipt, err := ownerReceipt(req.Header(), lgtmv1connect.TerminalServiceOpenTerminalProcedure, msg)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		values, err := settings.Read(ctx, tx)
		if err != nil {
			return nil, err
		}
		if !values.GetTerminalsEnabled() {
			return nil, errOff
		}
		p, err := resolvePlace(ctx, tx, msg.GetPlace())
		if err != nil {
			return nil, err
		}
		if !s.hub.Online(p.machineID) {
			return nil, errOffline
		}
		id, err := store.NewID()
		if err != nil {
			return nil, err
		}
		if _, err := insertTerminal(ctx, tx, id, name, p, time.Now()); err != nil {
			return nil, err
		}
		// The receipt's reply is the identifier and the folder, which a repeat needs again.
		return []byte(id + "\x00" + p.cwd), nil
	})
	if err != nil {
		return nil, publicError(err)
	}
	id, cwd, _ := strings.Cut(string(reply), "\x00")
	terminal, err := s.start(ctx, id, cwd, msg.GetCols(), msg.GetRows())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.OpenTerminalResponse{Terminal: terminal}), nil
}

// The refusals of an open before its record exists.
var (
	errOff     = store.NewDomainError(sentenceOff)
	errOffline = store.NewDomainError("The machine is not connected.")
)

// start asks the machine to open the shell of a new terminal. A repeated request finds the
// terminal open, or asks again for one that is still starting.
func (s *Service) start(ctx context.Context, id, cwd string, cols, rows uint32) (*lgtmv1.Terminal, error) {
	var r record
	var target *linkv1.FolderTarget
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		if r, err = readRecord(ctx, tx, id); err != nil {
			return err
		}
		// The shell starts only in the folder that the call names, which the machine checks (issue
		// 1718). A terminal of the machine opens in the machine's workspace.
		if r.placeKind == "machine" {
			target = foldertarget.Workspace()
			return nil
		}
		target, err = foldertarget.ForPath(ctx, tx, r.machineID, cwd)
		return err
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, refuse(connect.CodeNotFound, sentenceNotFound)
	case err != nil:
		return nil, publicerr.OrUnreachable(err)
	case r.state != stateStarting:
		return s.terminalView(r), nil
	}
	t, fresh := s.adopt(r)
	if !fresh {
		// Another request with the same key is opening it.
		return s.terminalView(r), nil
	}
	call, reply, err := s.hub.Open(ctx, r.machineID, &linkv1.MachineCall{Kind: &linkv1.MachineCall_OpenTerminal{OpenTerminal: &linkv1.OpenTerminal{
		TerminalId: id, Cwd: cwd, Cols: cols, Rows: rows, FolderTarget: target}}})
	if err == nil && reply.GetError() != nil {
		// The machine refused, so no shell runs: the terminal never was.
		s.discard(t)
		return nil, machineError(reply.GetError())
	}
	if err != nil {
		// The machine may have opened the shell, so the server closes it when it can.
		t.mu.Lock()
		t.closing = true
		t.mu.Unlock()
		_ = s.store.Write(context.WithoutCancel(ctx), func(ctx context.Context, tx *store.Tx) error {
			_, err := setState(ctx, tx, id, stateClosing, nil)
			return err
		})
		s.workers.Go(func() { t.pump(s.life, nil) })
		return nil, err
	}
	t.sync(0, reply.GetOpenTerminal())
	s.workers.Go(func() { t.pump(s.life, call) })
	err = s.store.Write(context.WithoutCancel(ctx), func(ctx context.Context, tx *store.Tx) error {
		_, err := setState(ctx, tx, id, stateOpen, nil)
		return err
	})
	if err != nil {
		return nil, publicerr.OrUnreachable(err)
	}
	r.state = stateOpen
	return s.terminalView(r), nil
}

// discard forgets a terminal that never opened, and its record.
func (s *Service) discard(t *live) {
	t.mu.Lock()
	t.ended = true
	t.idle.Stop()
	t.mu.Unlock()
	s.forget(t)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.life), 10*time.Second)
	defer cancel()
	_ = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM terminals WHERE id = $1 AND state = 'starting'`, t.id)
		return err
	})
}

// AttachTerminal streams a terminal's output from an offset to one page, with the holder of the
// input and the end.
func (s *Service) AttachTerminal(ctx context.Context, req *connect.Request[lgtmv1.AttachTerminalRequest], stream *connect.ServerStream[lgtmv1.AttachTerminalResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	verifier, ok := api.SessionVerifier(ctx)
	if !ok || s.sessions == nil {
		return refuse(connect.CodeUnauthenticated, sentenceSignIn)
	}
	if s.life.Err() != nil {
		return refuse(connect.CodeUnavailable, sentenceStopping)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stop := context.AfterFunc(s.life, func() { cancel(errStopping) })
	defer stop()
	// The session is checked again while the page stays attached.
	go func() {
		ticker := time.NewTicker(sessionCheck)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := s.sessions.Check(ctx, verifier); err != nil && ctx.Err() == nil {
					cancel(errSignedOut)
					return
				}
			}
		}
	}()
	a, err := s.attach(ctx, req.Msg.GetTerminalId(), req.Msg.GetOffset())
	if err != nil {
		return err
	}
	defer a.leave()
	for {
		change, err := a.next(ctx)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return streamError(ctx, err)
		}
		if err := transport.Send(ctx, func() error { return stream.Send(change) }); err != nil {
			return streamError(ctx, err)
		}
	}
}

var (
	errStopping  = errors.New(sentenceStopping)
	errSignedOut = errors.New(sentenceSignIn)
)

func streamError(ctx context.Context, err error) error {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errStopping):
		return refuse(connect.CodeUnavailable, sentenceStopping)
	case errors.Is(cause, errSignedOut):
		return refuse(connect.CodeUnauthenticated, sentenceSignIn)
	case ctx.Err() != nil:
		return connect.NewError(connect.CodeCanceled, errors.New("The request ended."))
	}
	return publicerr.OrUnreachable(err)
}

// WriteTerminal passes a page's input to the shell.
func (s *Service) WriteTerminal(ctx context.Context, req *connect.Request[lgtmv1.WriteTerminalRequest]) (*connect.Response[lgtmv1.WriteTerminalResponse], error) {
	msg := req.Msg
	if n := len(msg.GetData()); n < 1 || n > maxInputBytes {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInput)
	}
	if msg.GetSequence() < 1 {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	t, err := s.liveTerminal(ctx, msg.GetTerminalId())
	if err != nil {
		return nil, err
	}
	if err := t.write(ctx, msg.GetAttachId(), msg.GetSequence(), msg.GetData()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.WriteTerminalResponse{}), nil
}

type terminalSize struct{ cols, rows uint32 }

// ResizeTerminal uses the shell holder's size. An agent terminal follows the page that typed last,
// and the page that reported its size last while no attached page has typed.
func (s *Service) ResizeTerminal(ctx context.Context, req *connect.Request[lgtmv1.ResizeTerminalRequest]) (*connect.Response[lgtmv1.ResizeTerminalResponse], error) {
	msg := req.Msg
	if !validSize(msg.GetCols(), msg.GetRows()) {
		return nil, refuse(connect.CodeInvalidArgument, sentenceSize)
	}
	t, err := s.liveTerminal(ctx, msg.GetTerminalId())
	if err != nil {
		return nil, err
	}
	if t.agentID != nil {
		t.inputMu.Lock()
		defer t.inputMu.Unlock()
	}
	size := terminalSize{cols: msg.GetCols(), rows: msg.GetRows()}
	if err := t.withAgentInput(ctx, func(ctx context.Context) error {
		t.mu.Lock()
		page, err := t.inputPage(msg.GetAttachId())
		if err != nil {
			t.mu.Unlock()
			return err
		}
		if t.agentID != nil {
			page.size = size
			// Until a page types, and after the last writer left, the terminal follows the page
			// that reported its size last.
			if t.lastWriter != page.id && t.pages[t.lastWriter] != nil {
				t.mu.Unlock()
				return nil
			}
		}
		t.mu.Unlock()
		if t.agentID != nil {
			return t.resizeAgent(ctx, size)
		}
		return t.resizeOnMachine(ctx, size)
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.ResizeTerminalResponse{}), nil
}

// resizeAgent remembers a size only after the machine accepts it. The caller holds inputMu.
func (t *live) resizeAgent(ctx context.Context, size terminalSize) error {
	if t.agentSize == size {
		return nil
	}
	if err := t.resizeOnMachine(ctx, size); err != nil {
		return err
	}
	t.agentSize = size
	return nil
}

func (t *live) resizeOnMachine(ctx context.Context, size terminalSize) error {
	result, err := t.s.hub.Call(ctx, t.machineID, machinecalls.Request{Call: &linkv1.MachineCall{Kind: &linkv1.MachineCall_ResizeTerminal{
		ResizeTerminal: &linkv1.ResizeTerminal{TerminalId: t.id, Cols: size.cols, Rows: size.rows}}}})
	if err != nil {
		return err
	}
	if failure := result.Reply.GetError(); failure != nil {
		return machineError(failure)
	}
	return nil
}

// TakeOverTerminal gives the input of an owner shell to the asking page.
func (s *Service) TakeOverTerminal(ctx context.Context, req *connect.Request[lgtmv1.TakeOverTerminalRequest]) (*connect.Response[lgtmv1.TakeOverTerminalResponse], error) {
	t, err := s.liveTerminal(ctx, req.Msg.GetTerminalId())
	if err != nil {
		return nil, err
	}
	if err := t.withAgentInput(ctx, func(context.Context) error { return t.takeOver(req.Msg.GetAttachId()) }); err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.TakeOverTerminalResponse{}), nil
}

// RenameTerminal renames a terminal that has not ended.
func (s *Service) RenameTerminal(ctx context.Context, req *connect.Request[lgtmv1.RenameTerminalRequest]) (*connect.Response[lgtmv1.RenameTerminalResponse], error) {
	msg := req.Msg
	name := strings.TrimSpace(msg.GetName())
	if !validName(name) {
		return nil, refuse(connect.CodeInvalidArgument, sentenceName)
	}
	if !validIdentifier(msg.GetTerminalId()) {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	receipt, err := ownerReceipt(req.Header(), lgtmv1connect.TerminalServiceRenameTerminalProcedure, msg)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		r, err := readRecord(ctx, tx, msg.GetTerminalId())
		switch {
		case errors.Is(err, pgx.ErrNoRows) || err == nil && r.state == stateStarting:
			return nil, errNotFound
		case err != nil:
			return nil, err
		case r.agentID != nil:
			return nil, errBelongsToAgent
		case r.state != stateOpen:
			return nil, errEnded
		}
		if _, err := tx.Exec(ctx, `UPDATE terminals SET name = $2 WHERE id = $1`, r.id, name); err != nil {
			return nil, err
		}
		if err := tx.Record(store.ChangeRef{Topic: topic, Key: r.id, Change: store.Saved}); err != nil {
			return nil, err
		}
		r.name = name
		return proto.Marshal(&lgtmv1.RenameTerminalResponse{Terminal: r.view()})
	})
	if err != nil {
		return nil, publicError(err)
	}
	var response lgtmv1.RenameTerminalResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, publicerr.OrUnreachable(err)
	}
	return connect.NewResponse(&response), nil
}

// CloseTerminal closes a terminal. Closing one that ended already does nothing.
func (s *Service) CloseTerminal(ctx context.Context, req *connect.Request[lgtmv1.CloseTerminalRequest]) (*connect.Response[lgtmv1.CloseTerminalResponse], error) {
	id := req.Msg.GetTerminalId()
	if !validIdentifier(id) {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	receipt, err := ownerReceipt(req.Header(), lgtmv1connect.TerminalServiceCloseTerminalProcedure, req.Msg)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		r, err := readRecord(ctx, tx, id)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && r.state == stateStarting {
			return nil, errNotFound
		}
		if err == nil && r.agentID != nil {
			return nil, errBelongsToAgent
		}
		return []byte{}, err
	}); err != nil {
		return nil, publicError(err)
	}
	t, err := s.liveTerminal(ctx, id)
	var ce *connect.Error
	if errors.As(err, &ce) && ce.Message() == sentenceEnded {
		return connect.NewResponse(&lgtmv1.CloseTerminalResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	if err := t.close(ctx); err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.CloseTerminalResponse{}), nil
}

func validSize(cols, rows uint32) bool {
	return cols >= minCols && cols <= maxCols && rows >= minRows && rows <= maxRows
}

// ownerReceipt builds the owner's keyed receipt of a call. Each changing call needs a request key.
func ownerReceipt(header http.Header, procedure string, msg proto.Message) (store.Request, error) {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return store.Request{}, connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(msg)
	if err != nil {
		return store.Request{}, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	// The procedure opens the fingerprint, so that a call without fields has one too.
	fingerprint := binary.BigEndian.AppendUint64(nil, uint64(len(procedure)))
	fingerprint = append(fingerprint, procedure...)
	fingerprint = append(fingerprint, encoded...)
	const version = 1
	return store.Request{
		Key: keys[0], Caller: "owner", Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}, nil
}

func refuse(code connect.Code, sentence string) error {
	return connect.NewError(code, errors.New(sentence))
}

// machineError maps the machine's refusal of a terminal call.
func machineError(failure *linkv1.CallError) error {
	switch failure.GetKind() {
	case linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND:
		return refuse(connect.CodeNotFound, sentenceNoCheckout)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED:
		// The attached folder at the path is gone, is not a Git repository or holds another
		// repository, and the runner's sentence says which (issue 2033).
		return refuse(connect.CodeFailedPrecondition, foldertarget.Sentence(failure.GetDetail(), sentenceMachine))
	case linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY:
		return refuse(connect.CodeResourceExhausted, sentenceTooMany)
	case linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED:
		return refuse(connect.CodeUnimplemented, "The machine does not support terminals.")
	}
	return refuse(connect.CodeInternal, sentenceMachine)
}

// publicError maps a failure of a write to a code and a fixed sentence.
func publicError(err error) error {
	if errors.Is(err, errBelongsToAgent) {
		return connect.NewError(connect.CodeFailedPrecondition, errBelongsToAgent)
	}
	var ce *connect.Error
	switch {
	case errors.As(err, &ce):
		return ce
	case errors.Is(err, errOff):
		return refuse(connect.CodeFailedPrecondition, sentenceOff)
	case errors.Is(err, errOffline):
		return machinecalls.NotConnected()
	case errors.Is(err, errTooMany):
		return refuse(connect.CodeResourceExhausted, sentenceTooMany)
	case errors.Is(err, errNoPlace):
		return refuse(connect.CodeNotFound, sentenceNoPlace)
	case errors.Is(err, errNoCheckout):
		return refuse(connect.CodeNotFound, sentenceNoCheckout)
	case errors.Is(err, errNotFound):
		return refuse(connect.CodeNotFound, sentenceNotFound)
	case errors.Is(err, errEnded):
		return refuse(connect.CodeFailedPrecondition, sentenceEnded)
	case errors.Is(err, errName):
		return refuse(connect.CodeInvalidArgument, sentenceName)
	case errors.Is(err, errInvalid), errors.Is(err, store.ErrInvalidRequestKey), errors.Is(err, store.ErrInvalidRequest):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return publicerr.OrUnreachable(err)
}

func watchError(err error, sentSnapshot bool) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, watch.ErrWatchUnauthorized):
		if !sentSnapshot {
			return refuse(connect.CodeUnauthenticated, sentenceSignIn)
		}
		return connect.NewError(connect.CodeUnauthenticated, watch.ErrWatchUnauthorized)
	case errors.Is(err, watch.ErrAuthorizationUnavailable):
		return connect.NewError(connect.CodeUnavailable, watch.ErrAuthorizationUnavailable)
	case errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, store.ErrWatchLagged)
	case errors.Is(err, store.ErrFeedUnavailable):
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	case errors.Is(err, errStopping):
		return refuse(connect.CodeUnavailable, sentenceStopping)
	default:
		return publicerr.OrUnreachable(err)
	}
}

// UploadTerminalImage only transfers the file. The page inserts its reference
// through the ordinary ordered input stream if it still owns this shell.
func (s *Service) UploadTerminalImage(ctx context.Context, req *connect.Request[lgtmv1.UploadTerminalImageRequest]) (*connect.Response[lgtmv1.UploadTerminalImageResponse], error) {
	msg := req.Msg
	if n := len(msg.GetImage()); n < 1 || n > 8<<20 {
		return nil, refuse(connect.CodeInvalidArgument, "Paste a PNG or JPEG up to 8 MiB.")
	}
	t, err := s.liveTerminal(ctx, msg.GetTerminalId())
	if err != nil {
		return nil, err
	}
	if !t.machineShell {
		return nil, refuse(connect.CodeFailedPrecondition, "Paste images into a machine shell.")
	}
	t.mu.Lock()
	_, err = t.inputPage(msg.GetAttachId())
	t.mu.Unlock()
	if err != nil {
		return nil, err
	}
	result, err := s.hub.Call(ctx, t.machineID, machinecalls.Request{Call: &linkv1.MachineCall{Kind: &linkv1.MachineCall_TerminalImage{TerminalImage: &linkv1.TerminalImage{TerminalId: t.id, Size: uint64(len(msg.Image))}}}, Upload: msg.Image})
	if err != nil {
		return nil, err
	}
	name := result.Reply.GetTerminalImage().GetPath()
	if name == "" || len(name) > 2048 {
		return nil, refuse(connect.CodeFailedPrecondition, "The machine could not store this image. Check the runner version and the space available for this session.")
	}
	return connect.NewResponse(&lgtmv1.UploadTerminalImageResponse{Path: name}), nil
}

// ReportTerminalView replaces an ephemeral navigation snapshot. The shell's
// input owner alone can publish it. It never enters terminal input or output.
func (s *Service) ReportTerminalView(ctx context.Context, req *connect.Request[lgtmv1.ReportTerminalViewRequest]) (*connect.Response[lgtmv1.ReportTerminalViewResponse], error) {
	msg := req.Msg
	if proto.Size(msg) > 1024 {
		return nil, refuse(connect.CodeInvalidArgument, "The page description is too long.")
	}
	t, err := s.liveTerminal(ctx, msg.GetTerminalId())
	if err != nil {
		return nil, err
	}
	if !t.machineShell {
		return nil, refuse(connect.CodeFailedPrecondition, "This terminal is not an owner shell.")
	}
	t.viewMu.Lock()
	defer t.viewMu.Unlock()
	t.mu.Lock()
	_, err = t.inputPage(msg.GetAttachId())
	t.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if msg.GetView() != nil {
		t.viewOwner = msg.GetAttachId()
	} else {
		t.viewOwner = ""
	}
	return t.sendView(ctx, msg.GetView())
}

func (t *live) sendView(ctx context.Context, view *lgtmv1.StudioView) (*connect.Response[lgtmv1.ReportTerminalViewResponse], error) {
	result, err := t.s.hub.Call(ctx, t.machineID, machinecalls.Request{Call: &linkv1.MachineCall{
		Kind: &linkv1.MachineCall_TerminalView{TerminalView: &linkv1.TerminalView{TerminalId: t.id, View: view}},
	}})
	if err != nil {
		return nil, err
	}
	if result.Reply.GetTerminalView() == nil {
		return nil, refuse(connect.CodeFailedPrecondition, "This machine does not support sharing the Studio page.")
	}
	return connect.NewResponse(result.Reply.GetTerminalView()), nil
}
