package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"
)

// replyBeforeWriteReturns lets the fixture see the first request while the
// write is still in progress. Cancellation interrupts that write so the call
// exits with the reply still queued. Later writes are ordinary pipe writes.
type replyBeforeWriteReturns struct {
	io.WriteCloser
	first context.Context
}

func (w *replyBeforeWriteReturns) Write(p []byte) (int, error) {
	n, err := w.WriteCloser.Write(p)
	if w.first == nil || err != nil {
		return n, err
	}
	<-w.first.Done()
	err = w.first.Err()
	w.first = nil
	return 0, err
}

// The first write handles interruption itself when the session sets its deadline.
func (*replyBeforeWriteReturns) SetWriteDeadline(time.Time) error { return nil }

// TestSprint5CancelledCallReleasesQueuedReply is the test of finding 3 of the review of the
// client item. It extends TestSprint5AgentReplyBudget, which is frozen. A call is cancelled after
// the reader has queued its reply and before the call reads it. The session's count must return
// to the reader and lookahead, and the next call must receive its own reply.
func TestSprint5CancelledCallReleasesQueuedReply(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		a := newBudgetAgent(t)
		defer a.close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		a.session.process.Input = &replyBeforeWriteReturns{WriteCloser: a.session.process.Input, first: ctx}

		result := frozenSessionResult(t)
		var cancelledResult json.RawMessage
		done := a.startCall(ctx, &cancelledResult)
		a.write(budgetReply(a.request(), result))
		a.session.mu.Lock()
		queued := a.session.pending != nil && len(a.session.pending.reply) == 1
		a.session.mu.Unlock()
		if current, _ := a.count(); !queued || current < budgetFixed+len(result) {
			t.Fatalf("the blocked call has a queued reply: %t, with %d bytes charged", queued, current)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) || len(cancelledResult) != 0 {
			t.Fatalf("the cancelled call returned %v and %d result bytes", err, len(cancelledResult))
		}
		if current, _ := a.count(); current != 5_120 {
			t.Errorf("the session retained %d bytes after cancelling the call, want 5120", current)
		}

		next := budgetResult(256, 'n')
		var got json.RawMessage
		done = a.startCall(t.Context(), &got)
		a.write(budgetReply(a.request(), next))
		if err := <-done; err != nil || !bytes.Equal(got, next) {
			t.Errorf("the next call received %d of its %d reply bytes and returned %v", len(got), len(next), err)
		}
	})
}

// TestSprint5SessionReaderReplyBoundary is the test of finding 4 of the review of the client
// item. It proves the reply budget through the session's own reader, not through the
// readACPControl wrapper of the frozen TestSprint5ControlReplyBudget. The largest reply fits
// exactly, and one more byte ends the session.
func TestSprint5SessionReaderReplyBoundary(t *testing.T) {
	t.Parallel()
	// The reader and lookahead use 5,120 bytes. While the decoder grows the
	// result, the original 128-byte prefix is also live.
	const largestResult = 65_536 - 5_120 - 128
	for _, tc := range []struct {
		name string
		size int
	}{
		{"fits_with_reader_and_prefix", largestResult},
		{"one_byte_over", largestResult + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				a := newBudgetAgent(t)
				defer a.close()
				result := budgetResult(tc.size, 'r')
				var got json.RawMessage
				done := a.startCall(t.Context(), &got)
				a.write(budgetReply(a.request(), result))
				err := <-done
				current, peak := a.count()
				if peak != outputBudget {
					t.Errorf("the session ledger peaked at %d bytes, want %d", peak, outputBudget)
				}
				if tc.size == largestResult {
					if err != nil || !bytes.Equal(got, result) || a.ended() || current != 5_120 {
						t.Errorf("the fitting reply delivered %d of %d bytes with error %v, session ended: %t, credit: %d",
							len(got), len(result), err, a.ended(), current)
					}
				} else if err == nil || len(got) != 0 || !a.ended() || !errors.Is(a.session.readErr, errACPFrame) || current != 0 {
					t.Errorf("the oversized reply delivered %d bytes with error %v, session ended: %t, credit: %d",
						len(got), err, a.ended(), current)
				}
			})
		})
	}
}
