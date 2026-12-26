// Package diagnostics answers one request on the current approved runner link.
package diagnostics

import (
	"log/slog"
	"runtime"
	"sync"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/diagnosticlog"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Request is owned by the stream loop. Consuming a request prevents an old
// subscription from continuing after a lost reply or on a replacement link.
type Request uint64

// Sample screens by construction. The only inputs are counters and a flag.
// In particular, a held report contributes no text, even in escaped form.
func (r *Request) Sample(approved bool, sent uint64, held bool) *linkv1.RunnerDiagnostic {
	generation := *r
	*r = 0
	if !approved || generation == 0 {
		return nil
	}
	return &linkv1.RunnerDiagnostic{
		Generation: uint64(generation), Goroutines: uint32(runtime.NumGoroutine()),
		LastSentEvent: sent, ReplayHeld: held,
	}
}

// Buffer belongs to a runner run, so a disconnect can be reported on the
// replacement link. Only the same capture generation can drain its events.
type Buffer struct {
	mu         sync.Mutex
	generation uint64
	until      time.Time
	trace      diagnosticlog.Trace
	rows       []*web.DiagnosticLog
	dropped    uint32
}

func (b *Buffer) Handler() slog.Handler {
	return diagnosticlog.Handler{Record: func(_ string, row *web.DiagnosticLog) {
		b.record(func(*diagnosticlog.Trace) *web.DiagnosticLog { return row })
	}}
}

func (b *Buffer) Request(generation uint64) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if generation != b.generation || time.Now().After(b.until) {
		b.rows, b.dropped, b.trace = nil, 0, diagnosticlog.Trace{}
	}
	b.generation = generation
	b.until = time.Now().Add(30 * time.Second)
}

func (b *Buffer) record(event func(*diagnosticlog.Trace) *web.DiagnosticLog) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.generation == 0 || time.Now().After(b.until) {
		return
	}
	row := event(&b.trace)
	if row == nil {
		return
	}
	if len(b.rows) == 64 {
		b.dropped++
		b.rows = b.rows[1:]
	}
	b.rows = append(b.rows, row)
}

func (b *Buffer) Command(c *linkv1.Command) {
	b.record(func(t *diagnosticlog.Trace) *web.DiagnosticLog { return t.Command("command_received", c) })
}

func (b *Buffer) Result(r *linkv1.CommandResult) {
	b.record(func(t *diagnosticlog.Trace) *web.DiagnosticLog { return t.Result(r) })
}

func (b *Buffer) Event(e *linkv1.Event) {
	b.record(func(t *diagnosticlog.Trace) *web.DiagnosticLog { return t.Report(e) })
}

// Attach runs under the outgoing filter lock. A newly registered credential
// may match an identifier that was safe when the record was created.
func (b *Buffer) Attach(sample *linkv1.RunnerDiagnostic, secret func(string) bool) {
	if b == nil || sample == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if sample.Generation != b.generation || time.Now().After(b.until) {
		return
	}
	sample.Dropped = b.dropped
	for _, row := range b.rows {
		if secret(row.Name) || secret(row.Code) || secret(row.AgentId) || secret(row.StartId) || secret(row.CommandId) {
			sample.Dropped++
			continue
		}
		sample.Logs = append(sample.Logs, row)
	}
	b.rows, b.dropped = nil, 0
}
