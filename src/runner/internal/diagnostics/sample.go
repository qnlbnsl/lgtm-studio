// Package diagnostics answers one request on the current approved runner link.
package diagnostics

import (
	"runtime"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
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
