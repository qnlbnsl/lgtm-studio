// Package diagnostics keeps a bounded, session-private activity log in memory.
package diagnostics

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"

	"connectrpc.com/connect"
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
	rows [capacity]*web.DiagnosticRecord
	next int
}

func (h *history) append(event web.DiagnosticEvent, runner string, routines uint32, number uint64) {
	h.rows[h.next] = &web.DiagnosticRecord{
		UnixMillis: time.Now().UnixMilli(), Event: event, RunnerId: runner,
		Goroutines: routines, EventNumber: number,
	}
	h.next = (h.next + 1) % capacity
}

type capture struct {
	owner          auth.Verifier
	permit         watch.Permit
	expiry         *time.Timer
	server, runner history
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
		s.generation++
		c := &capture{owner: owner, permit: permit}
		c.server.append(web.DiagnosticEvent_DIAGNOSTIC_EVENT_CAPTURE_STARTED, "", uint32(runtime.NumGoroutine()), 0)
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
	h := &c.server
	if component == web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_RUNNER {
		h = &c.runner
	}
	now := time.Now()
	cutoff := now.Add(-window).UnixMilli()
	for i := 1; i <= capacity; i++ {
		row := h.rows[(capacity+h.next-i)%capacity]
		if row != nil && row.UnixMillis >= cutoff && row.UnixMillis <= now.UnixMilli() {
			result.Records = append(result.Records, row)
		}
	}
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
	c.server.append(web.DiagnosticEvent_DIAGNOSTIC_EVENT_HEARTBEAT_RECEIVED, id, uint32(runtime.NumGoroutine()), 0)
	if sample != nil && sample.Generation == s.generation && sample.Goroutines > 0 {
		event := web.DiagnosticEvent_DIAGNOSTIC_EVENT_RUNNER_SAMPLE
		if sample.ReplayHeld {
			event = web.DiagnosticEvent_DIAGNOSTIC_EVENT_REPLAY_HELD
		}
		c.runner.append(event, id, sample.Goroutines, sample.LastSentEvent)
	}
	return s.generation
}

func (s *Service) Applied(id string, number uint64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.current(); c != nil {
		c.server.append(web.DiagnosticEvent_DIAGNOSTIC_EVENT_REPORT_APPLIED, id, uint32(runtime.NumGoroutine()), number)
	}
}
