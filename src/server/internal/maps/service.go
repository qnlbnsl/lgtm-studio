// Package maps answers MapService, stage 2, part 9, sprint G. The codebase map is Floorplan's page
// in the checkout of a project's lead, or in a repository's main checkout. The server asks the
// agent to build it with a message, reads its facts from the machine with StatMap, and serves its
// page in a frame on a display port.
package maps

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
)

// BuildMessage is the message from LGTM Studio that asks an agent for the map.
const BuildMessage = "Build the codebase map with Floorplan in your checkout, or bring it up to date."

// The production timing of the part.
const (
	// defaultPoll is how often a watched map is read while a page watches it.
	defaultPoll = 30 * time.Second
	// turnRecheck is how long after the end of a turn the map is read once more, because the
	// end's write may commit after the first read.
	turnRecheck = time.Second
)

// pagePolicy is the Content Security Policy of the map's page. The page may run its scripts and
// open links, and it may not make background requests, peer connections or form submissions.
const pagePolicy = "default-src 'self' 'unsafe-inline' 'unsafe-eval' data: blob: https:; connect-src 'none'; " +
	"form-action 'none'; webrtc 'block'; sandbox allow-scripts allow-popups"

// Machines sends machine calls. The hub of service streams implements it.
type Machines interface {
	Call(ctx context.Context, machineID string, req machinecalls.Request) (machinecalls.Result, error)
}

// Deliver sends an agent a message from LGTM Studio in the caller's write, which holds the
// machine's lock. It returns the turn that the message belongs to.
type Deliver func(ctx context.Context, tx *store.Tx, machineID, agentID, text string) (uint64, error)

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
	// Shutdown ends every watch when it ends.
	Shutdown context.Context
	Held     Held
	Deliver  Deliver
	// CannotReceive reports whether Deliver's error means that the agent cannot receive a message
	// now.
	CannotReceive func(error) bool
	Display       *display.Listener
	// Poll shortens the interval of a watched map in tests.
	Poll time.Duration
}

// Service answers MapService.
type Service struct {
	lgtmv1connect.UnimplementedMapServiceHandler
	options  Options
	machines Machines

	mu      sync.Mutex
	entries map[string]*entry
}

// entry is what the server keeps in memory of one map: its watchers and the build it waits for.
// The build is lost when the server restarts, and the next turn's end or read shows the map.
type entry struct {
	watchers int
	// changed closes when the map may have changed, and a new channel takes its place.
	changed chan struct{}
	build   *build
}

// build is the turn of the agent that builds the map.
type build struct {
	agentID string
	turn    uint64
}

// New creates the Maps part.
func New(options Options) *Service {
	if options.Poll <= 0 {
		options.Poll = defaultPoll
	}
	return &Service{options: options, entries: make(map[string]*entry)}
}

// SetMachines installs the hub that reads the map from its machine.
func (s *Service) SetMachines(machines Machines) { s.machines = machines }

// Register observes the end of each turn, so that a map that was being built is read again.
func (s *Service) Register(parts Parts) error {
	return parts.RegisterPart(link.PartHooks{
		ReportObserved: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportTurnEnded: s.turnEnded,
		},
	})
}

// entryOf returns the entry of a map, and makes it. The caller holds the lock.
func (s *Service) entryOf(key string) *entry {
	e := s.entries[key]
	if e == nil {
		e = &entry{changed: make(chan struct{})}
		s.entries[key] = e
	}
	return e
}

// signal tells every watcher of an entry that the map may have changed. The caller holds the lock.
func (e *entry) signal() {
	close(e.changed)
	e.changed = make(chan struct{})
}

// forget drops an entry that nothing needs. The caller holds the lock.
func (s *Service) forget(key string) {
	if e := s.entries[key]; e != nil && e.watchers == 0 && e.build == nil {
		delete(s.entries, key)
	}
}

// turnEnded wakes the watchers of every map whose agent ended a turn. It changes nothing else, so
// a write that rolls back leaves nothing wrong behind; the watcher reads the agent's turn itself.
func (s *Service) turnEnded(_ context.Context, _ *store.Tx, _ string, event *linkv1.Event) error {
	agentID := event.GetTurnEnded().GetAgentId()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		if e.build != nil && e.build.agentID == agentID {
			e.signal()
		}
	}
	return nil
}

// building reports whether the map waits for its agent's turn. A turn that ended ends the build.
func (s *Service) building(key string, p place) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[key]
	if e == nil || e.build == nil {
		return false
	}
	if e.build.agentID == p.agentID && p.activeTurn != nil && uint64(*p.activeTurn) == e.build.turn {
		return true
	}
	e.build = nil
	s.forget(key)
	return false
}

// WatchMap sends the state of one map on open, and again whenever it changes: every 30 seconds,
// after a build is asked for, and after the agent's turn ends.
func (s *Service) WatchMap(ctx context.Context, req *connect.Request[lgtmv1.WatchMapRequest], stream *connect.ServerStream[lgtmv1.WatchMapResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	t, err := newTarget(req.Msg.GetProjectId(), req.Msg.GetRepositoryId())
	if err != nil {
		return publicError(err)
	}
	verifier, ok := api.SessionVerifier(ctx)
	if !ok || s.options.Sessions == nil {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
	}
	if shutdown := s.options.Shutdown; shutdown != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(shutdown, cancel)
		defer stop()
	}
	check := func(ctx context.Context) error { return s.checkSession(ctx, verifier) }
	err = s.follow(ctx, t, check, func(ctx context.Context, current *lgtmv1.CodebaseMap) error {
		return transport.Send(ctx, func() error { return stream.Send(&lgtmv1.WatchMapResponse{Map: current}) })
	})
	if err != nil && ctx.Err() != nil && s.options.Shutdown != nil && s.options.Shutdown.Err() != nil {
		return connect.NewError(connect.CodeUnavailable, errors.New("The server is stopping."))
	}
	return err
}

// follow reads one map on open, every 30 seconds, after a build is asked for, and after the
// agent's turn ends, and sends each change, until ctx ends. check ends it when the session ends.
func (s *Service) follow(ctx context.Context, t target, check func(context.Context) error,
	send func(context.Context, *lgtmv1.CodebaseMap) error) error {
	key := t.key()
	s.mu.Lock()
	s.entryOf(key).watchers++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.entries[key].watchers--
		s.forget(key)
		s.mu.Unlock()
	}()

	ticker := time.NewTicker(s.options.Poll)
	defer ticker.Stop()
	var recheck <-chan time.Time
	var last *lgtmv1.CodebaseMap
	var lastStat *linkv1.MapStat
	var lastMachineID, lastPath string
	for {
		s.mu.Lock()
		changed := s.entryOf(key).changed
		s.mu.Unlock()
		if err := check(ctx); err != nil {
			return err
		}
		p, err := s.readPlace(ctx, t)
		if err != nil {
			return publicError(err)
		}
		if p.machineID != lastMachineID || p.path != lastPath {
			lastStat = nil
			lastMachineID, lastPath = p.machineID, p.path
		}
		if stat := s.stat(ctx, p); stat != nil {
			lastStat = stat
		}
		current := view(t, s.building(key, p), lastStat)
		if last == nil || !proto.Equal(current, last) {
			if err := send(ctx, current); err != nil {
				return err
			}
			last = current
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			recheck = nil
		case <-recheck:
			recheck = nil
		case <-changed:
			recheck = time.After(turnRecheck)
		}
	}
}

// checkSession ends a watch whose session ended.
func (s *Service) checkSession(ctx context.Context, verifier auth.Verifier) error {
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return s.options.Sessions.CheckInRead(ctx, tx, verifier)
	})
	if errors.Is(err, auth.ErrNoSession) {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in again to reopen this watch."))
	}
	return publicError(err)
}

// BuildMap sends the agent of the map the message from LGTM Studio. The map is being built until
// the turn of that message ends.
func (s *Service) BuildMap(ctx context.Context, req *connect.Request[lgtmv1.BuildMapRequest]) (*connect.Response[lgtmv1.BuildMapResponse], error) {
	t, err := newTarget(req.Msg.GetProjectId(), req.Msg.GetRepositoryId())
	if err != nil {
		return nil, publicError(err)
	}
	reply, err := s.write(ctx, req.Header(), lgtmv1connect.MapServiceBuildMapProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			p, err := resolve(ctx, tx, t)
			if err != nil {
				return nil, err
			}
			if p.agentID == "" {
				return nil, errNoAgent
			}
			held, err := s.options.Held(ctx, tx, p.machineID)
			if err != nil {
				return nil, err
			}
			if !held {
				return nil, errNotConnected
			}
			// Deliver can steer a live turn. Check again after taking the machine
			// lock so a map request cannot interrupt an import or other work.
			current, err := resolve(ctx, tx, t)
			if err != nil {
				return nil, err
			}
			if current.machineID != p.machineID || current.agentID != p.agentID || current.path != p.path {
				return nil, errAgentBusy
			}
			if current.activeTurn != nil {
				return nil, errActiveTurn
			}
			turn, err := s.options.Deliver(ctx, tx, p.machineID, p.agentID, BuildMessage)
			if err != nil {
				if s.options.CannotReceive != nil && s.options.CannotReceive(err) {
					return nil, errAgentBusy
				}
				return nil, err
			}
			return []byte(p.agentID + " " + strconv.FormatUint(turn, 10)), nil
		})
	if err != nil {
		return nil, publicError(err)
	}
	agentID, turn, ok := strings.Cut(string(reply), " ")
	number, parseErr := strconv.ParseUint(turn, 10, 64)
	if ok && parseErr == nil {
		s.mu.Lock()
		e := s.entryOf(t.key())
		e.build = &build{agentID: agentID, turn: number}
		e.signal()
		s.mu.Unlock()
	}
	return connect.NewResponse(&lgtmv1.BuildMapResponse{}), nil
}

// write runs a changing call once. With a request key, the store keeps the call's receipt and a
// repeated key answers the stored reply. Without one, the call runs as it is.
func (s *Service) write(ctx context.Context, header http.Header, procedure string, request proto.Message,
	apply func(context.Context, *store.Tx) ([]byte, error)) ([]byte, error) {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) == 0 {
		return s.options.Store.WriteOnce(ctx, store.Request{}, apply)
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

// OpenMap opens a frame of the map's page on a display port of its own, for ten minutes.
func (s *Service) OpenMap(ctx context.Context, req *connect.Request[lgtmv1.OpenMapRequest]) (*connect.Response[lgtmv1.OpenMapResponse], error) {
	t, err := newTarget(req.Msg.GetProjectId(), req.Msg.GetRepositoryId())
	if err != nil {
		return nil, publicError(err)
	}
	p, err := s.readPlace(ctx, t)
	if err != nil {
		return nil, publicError(err)
	}
	if err := s.checkPage(ctx, p); err != nil {
		return nil, publicError(err)
	}
	if s.options.Display == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("The server has no display ports."))
	}
	frame, err := s.options.Display.Open(ctx, display.Spec{Kind: display.KindPage, Owner: frameOwner(t), Handler: s.page(t)})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.OpenMapResponse{Frame: &lgtmv1.MapFrame{
		Id: frame.ID, Url: frame.URL, ExpiresAt: timestamppb.New(frame.ExpiresAt),
	}}), nil
}

// frameOwner names the frames of one map.
func frameOwner(t target) string { return "map:" + t.key() }

// ReleaseMap ends a frame of a map. A frame that already ended is not an error.
func (s *Service) ReleaseMap(_ context.Context, req *connect.Request[lgtmv1.ReleaseMapRequest]) (*connect.Response[lgtmv1.ReleaseMapResponse], error) {
	id := req.Msg.GetId()
	if id == "" || len(id) > maxIdentifier {
		return nil, publicError(errInvalid)
	}
	if s.options.Display != nil {
		if owner, ok := s.options.Display.Owner(id); ok && strings.HasPrefix(owner, "map:") {
			s.options.Display.Release(id)
		}
	}
	return connect.NewResponse(&lgtmv1.ReleaseMapResponse{}), nil
}

// page serves the map's page and nothing else. Each request reads the page from its checkout, so a
// reload shows the newest map.
func (s *Service) page(t target) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/"+pageName {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "The map's page is only read.", http.StatusMethodNotAllowed)
			return
		}
		failed := func(err error) {
			status := http.StatusBadGateway
			if errors.Is(err, errNoMap) || errors.Is(err, errNotRegular) {
				status = http.StatusNotFound
			}
			sentence := "The map could not be read."
			var ce *connect.Error
			if errors.As(publicError(err), &ce) {
				sentence = ce.Message()
			}
			http.Error(w, sentence, status)
		}
		p, err := s.readPlace(r.Context(), t)
		if err != nil {
			failed(err)
			return
		}
		if err := s.checkPage(r.Context(), p); err != nil {
			failed(err)
			return
		}
		page, err := s.readPage(r.Context(), p)
		if err != nil {
			failed(err)
			return
		}
		header := w.Header()
		header.Set("Content-Type", "text/html; charset=utf-8")
		header.Set("Content-Security-Policy", pagePolicy)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Cache-Control", "no-store")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Content-Length", strconv.Itoa(len(page)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(page)
		}
	})
}
