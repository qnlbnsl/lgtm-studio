package settings

import (
	"context"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ExitRestart is the exit status of a restart. The stack's restart policy starts the server again.
const ExitRestart = 75

const (
	// answerGrace lets the reply of RestartServer leave before the server stops.
	answerGrace = 100 * time.Millisecond
	// restartDelay is the time from the answer to the end of the process.
	restartDelay = time.Second
	// drainLimit bounds the wait for the server to release its lock before the process ends.
	drainLimit = 15 * time.Second
)

var errNoRestart = errors.New("This server cannot restart itself.")

// RestartServer answers, then ends every watch, and ends the process one second later with exit
// status 75. A repeated request key does not restart again.
func (s *Service) RestartServer(ctx context.Context, req *connect.Request[lgtmv1.RestartServerRequest]) (*connect.Response[lgtmv1.RestartServerResponse], error) {
	if s.options.Restart == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errNoRestart)
	}
	receipt, err := ownerReceipt(req.Header(), lgtmv1connect.SettingsServiceRestartServerProcedure)
	if err != nil {
		return nil, err
	}
	first := false
	if _, err := s.store.WriteOnce(ctx, receipt, func(context.Context, *store.Tx) ([]byte, error) {
		first = true
		return []byte{}, nil
	}); err != nil {
		return nil, settingsError(err)
	}
	if first {
		s.options.Restart()
	}
	return connect.NewResponse(&lgtmv1.RestartServerResponse{}), nil
}

// Restarter ends the server process for a restart, once. The server calls Exit after it has
// released its lock and before its Wait returns, so that the program cannot end first with its own
// exit status.
type Restarter struct {
	once sync.Once
	// stop ends the server's lifetime: every watch ends and the requests drain.
	stop func()
	// exit ends the process.
	exit func(int)
	// grace and delay are answerGrace and restartDelay, and drain is drainLimit; a test shortens
	// them.
	grace, delay, drain time.Duration

	mu        sync.Mutex
	requested bool
	deadline  time.Time
}

// NewRestarter returns the restart of a server. exit is os.Exit in the server program.
func NewRestarter(stop func(), exit func(int)) *Restarter {
	return &Restarter{stop: stop, exit: exit, grace: answerGrace, delay: restartDelay, drain: drainLimit}
}

// Restart starts the restart in the background and returns at once. Later calls do nothing.
func (r *Restarter) Restart() {
	r.once.Do(func() {
		r.mu.Lock()
		r.requested, r.deadline = true, time.Now().Add(r.delay)
		r.mu.Unlock()
		go r.run()
	})
}

// Requested reports whether a restart was asked for.
func (r *Restarter) Requested() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.requested
}

// run lets the answer leave, ends the server's lifetime, and ends the process itself when the
// server has not done so within the drain limit.
func (r *Restarter) run() {
	time.Sleep(r.grace)
	r.stop()
	time.Sleep(r.drain)
	r.Exit()
}

// Exit ends the process with status 75, no earlier than one second after the request.
func (r *Restarter) Exit() {
	r.mu.Lock()
	deadline := r.deadline
	r.mu.Unlock()
	if wait := time.Until(deadline); wait > 0 {
		time.Sleep(wait)
	}
	r.exit(ExitRestart)
}
