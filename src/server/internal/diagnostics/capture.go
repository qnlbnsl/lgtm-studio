// Package diagnostics keeps a bounded, session-private activity log in memory.
package diagnostics

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"log/slog"
	"runtime"
	"sort"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/diagnosticlog"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

const (
	lifetime = 30 * time.Minute
	capacity = 512
)

type history struct {
	rows    [capacity]*web.DiagnosticRecord
	next    int
	dropped uint64
}

func (h *history) append(event web.DiagnosticEvent, runner string, routines uint32, number uint64) *web.DiagnosticRecord {
	if h.rows[h.next] != nil {
		h.dropped++
	}
	h.rows[h.next] = &web.DiagnosticRecord{
		UnixMillis: time.Now().UnixMilli(), Event: event, RunnerId: runner,
		Goroutines: routines, EventNumber: number,
	}
	row := h.rows[h.next]
	h.next = (h.next + 1) % capacity
	return row
}

type capture struct {
	owner    auth.Verifier
	permit   watch.Permit
	expiry   *time.Timer
	byRunner map[string]*bucket
}

type bucket struct {
	server, runner history
	trace          diagnosticlog.Trace
}

func (c *capture) bucket(id string) *bucket {
	if c.byRunner == nil {
		c.byRunner = make(map[string]*bucket)
	}
	if c.byRunner[id] == nil {
		c.byRunner[id] = new(bucket)
	}
	return c.byRunner[id]
}

type Service struct {
	session    func(context.Context) (auth.Verifier, bool)
	sessions   *auth.Sessions
	mu         sync.Mutex
	generation uint64
	active     *capture
}

func New(life context.Context, sessions *auth.Sessions, session func(context.Context) (auth.Verifier, bool)) *Service {
	s := &Service{sessions: sessions, session: session}
	context.AfterFunc(life, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.stop()
	})
	return s
}

// All callers hold mu. The same permit as a live watch fences revocation
// and expiry without looking up a session for every runner frame.
func (s *Service) current() *capture {
	if s.active != nil && s.active.permit.Admit() != nil {
		s.stop()
	}
	return s.active
}

func (s *Service) stop() {
	if s.active != nil {
		s.active.expiry.Stop()
		s.active = nil
	}
}

func denied() error {
	return connect.NewError(connect.CodePermissionDenied, errors.New("Diagnostics belong to another session."))
}

func (s *Service) SetDiagnostics(ctx context.Context, req *connect.Request[web.SetDiagnosticsRequest]) (*connect.Response[web.SetDiagnosticsResponse], error) {
	owner, ok := s.session(ctx)
	if !ok {
		return nil, denied()
	}
	permit, err := s.sessions.StreamPermit(ctx, owner)
	if err != nil {
		return nil, denied()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.current(); c != nil && c.owner != owner {
		return nil, denied()
	}
	if permit.Admit() != nil {
		return nil, denied()
	}
	if !req.Msg.Enabled {
		s.stop()
	} else if s.active == nil {
		// A runner may survive a server restart.
		var nonce [8]byte
		rand.Read(nonce[:])
		s.generation = binary.BigEndian.Uint64(nonce[:]) | 1
		c := &capture{owner: owner, permit: permit}
		c.bucket("").server.append(web.DiagnosticEvent_DIAGNOSTIC_EVENT_CAPTURE_STARTED, "", uint32(runtime.NumGoroutine()), 0)
		s.active = c
		c.expiry = time.AfterFunc(lifetime, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.active == c {
				s.stop()
			}
		})
	}
	return connect.NewResponse(&web.SetDiagnosticsResponse{}), nil
}

func (s *Service) QueryDiagnostics(ctx context.Context, req *connect.Request[web.QueryDiagnosticsRequest]) (*connect.Response[web.QueryDiagnosticsResponse], error) {
	owner, ok := s.session(ctx)
	if !ok {
		return nil, denied()
	}
	window := time.Duration(req.Msg.LastSeconds) * time.Second
	component := req.Msg.Component
	if window <= 0 || window > lifetime || (component != web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_SERVER && component != web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_RUNNER) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("Invalid diagnostic filter."))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.current()
	result := &web.QueryDiagnosticsResponse{Enabled: c != nil}
	if c == nil {
		return connect.NewResponse(result), nil
	}
	if c.owner != owner {
		return nil, denied()
	}
	now := time.Now()
	cutoff := now.Add(-window).UnixMilli()
	for key, b := range c.byRunner {
		if req.Msg.RunnerId != "" && key != "" && key != req.Msg.RunnerId {
			continue
		}
		h := &b.server
		if component == web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_RUNNER {
			h = &b.runner
		}
		result.Dropped += h.dropped
		for i := 1; i <= capacity; i++ {
			row := h.rows[(capacity+h.next-i)%capacity]
			if row == nil || row.UnixMillis < cutoff || row.UnixMillis > now.UnixMilli() {
				continue
			}
			if req.Msg.AgentId != "" && row.Log.GetAgentId() != req.Msg.AgentId {
				continue
			}
			if req.Msg.RunnerId != "" && row.RunnerId != req.Msg.RunnerId {
				continue
			}
			result.Records = append(result.Records, row)
		}
	}
	sort.SliceStable(result.Records, func(i, j int) bool { return result.Records[i].UnixMillis > result.Records[j].UnixMillis })
	return connect.NewResponse(result), nil
}

// Heartbeat accepts only an approved, current stream. Copy fields individually
// so unknown protocol fields and runner-controlled strings cannot enter storage.
func (s *Service) Heartbeat(id string, sample *linkv1.RunnerDiagnostic) uint64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.current()
	if c == nil {
		return 0
	}
	b := c.bucket(id)
	b.server.append(web.DiagnosticEvent_DIAGNOSTIC_EVENT_HEARTBEAT_RECEIVED, id, uint32(runtime.NumGoroutine()), 0)
	if sample != nil && sample.Generation == s.generation && sample.Goroutines > 0 {
		event := web.DiagnosticEvent_DIAGNOSTIC_EVENT_RUNNER_SAMPLE
		if sample.ReplayHeld {
			event = web.DiagnosticEvent_DIAGNOSTIC_EVENT_REPLAY_HELD
		}
		b.runner.dropped += uint64(sample.Dropped)
		for i, entry := range sample.Logs {
			if i == 64 {
				b.runner.dropped += uint64(len(sample.Logs) - i)
				break
			}
			if row := diagnosticlog.Screen(entry); row != nil {
				b.runner.append(web.DiagnosticEvent_DIAGNOSTIC_EVENT_LOG, id, 0, 0).Log = row
			}
		}
		b.runner.append(event, id, sample.Goroutines, sample.LastSentEvent)
	}
	return s.generation
}

func (s *Service) Handler() slog.Handler {
	return diagnosticlog.Handler{Record: func(id string, row *web.DiagnosticLog) {
		s.record(id, 0, func(*diagnosticlog.Trace) *web.DiagnosticLog { return row })
	}}
}

func (s *Service) record(id string, number uint64, makeRow func(*diagnosticlog.Trace) *web.DiagnosticLog) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.current()
	if c == nil {
		return
	}
	b := c.bucket(id)
	row := makeRow(&b.trace)
	if row != nil {
		b.server.append(web.DiagnosticEvent_DIAGNOSTIC_EVENT_LOG, id, 0, number).Log = row
	} else if number != 0 {
		b.server.append(web.DiagnosticEvent_DIAGNOSTIC_EVENT_REPORT_APPLIED, id, uint32(runtime.NumGoroutine()), number)
	}
}

func (s *Service) Applied(id string, event *linkv1.Event) {
	s.record(id, event.GetNumber(), func(t *diagnosticlog.Trace) *web.DiagnosticLog { return t.Report(event) })
}

func (s *Service) Command(id string, cmd *linkv1.Command) {
	s.record(id, 0, func(t *diagnosticlog.Trace) *web.DiagnosticLog { return t.Command("command_sent", cmd) })
}

func (s *Service) Result(id string, result *linkv1.CommandResult) {
	s.record(id, 0, func(t *diagnosticlog.Trace) *web.DiagnosticLog { return t.Result(result) })
}

// Unauthenticated peers cannot allocate a history by claiming a new identity.
func (s *Service) Closed(id string, admitted bool, code string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.current()
	if c == nil {
		return
	}
	key, name := id, "link_disconnected"
	if !admitted {
		key, name = "", "link_refused"
	}
	row := diagnosticlog.Screen(&web.DiagnosticLog{Name: name, Code: code, Level: "warn"})
	c.bucket(key).server.append(web.DiagnosticEvent_DIAGNOSTIC_EVENT_LOG, diagnosticlog.ID(id), 0, 0).Log = row
}
