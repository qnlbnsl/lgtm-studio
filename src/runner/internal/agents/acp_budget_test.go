package agents

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests of issues 1802 and 1803 drive the session's own reader through in-memory pipes.
// No harness and no guard run.

const (
	// budgetReaderSize is the size of the buffered reader that acpSession.read creates.
	budgetReaderSize = 4096
	// budgetFixed is the part of the agent's count that a reply cannot use.
	budgetFixed = budgetReaderSize + acpLookahead
)

// budgetAgent plays the adapter's side of one session and records the session's count.
type budgetAgent struct {
	t        *testing.T
	session  *acpSession
	requests *bufio.Reader
	input    *io.PipeReader
	output   *io.PipeWriter

	mu            sync.Mutex
	current, high int
	reports       int
}

func newBudgetAgent(t *testing.T) *budgetAgent {
	t.Helper()
	inputReader, inputWriter := io.Pipe()
	outputReader, outputWriter := io.Pipe()
	a := &budgetAgent{t: t, requests: bufio.NewReader(inputReader), input: inputReader, output: outputWriter}
	a.session = &acpSession{
		process: &guardProcess{Input: inputWriter, Output: outputReader},
		writer:  make(chan struct{}, 1), done: make(chan struct{}), drained: make(chan struct{}),
	}
	a.session.creditReport = func(used int) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.current, a.high = used, max(a.high, used)
		a.reports++
	}
	go a.session.read()
	return a
}

// close ends the session's reader. Every goroutine of the bubble returns.
func (a *budgetAgent) close() {
	_ = a.output.Close()
	_ = a.input.Close()
	<-a.session.drained
}

func (a *budgetAgent) count() (current, high int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.current, a.high
}

// resetHigh starts a new high-water mark at the current count.
func (a *budgetAgent) resetHigh() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.high = a.current
}

// request reads the next request that the session wrote and returns its identifier.
func (a *budgetAgent) request() uint64 {
	a.t.Helper()
	line, err := a.requests.ReadBytes('\n')
	var request struct {
		ID uint64 `json:"id"`
	}
	if err != nil || json.Unmarshal(line, &request) != nil || request.ID == 0 {
		a.t.Fatal("the session did not write a numbered request")
	}
	return request.ID
}

// write sends one frame and waits until the session's reader is idle again.
func (a *budgetAgent) write(frame string) {
	a.t.Helper()
	written := make(chan error, 1)
	go func() { _, err := io.WriteString(a.output, frame); written <- err }()
	synctest.Wait()
	select {
	case err := <-written:
		if err != nil {
			a.t.Fatal("the session's reader abandoned the fixture frame")
		}
	default:
		a.t.Fatal("the session's reader did not consume the fixture frame")
	}
}

func (a *budgetAgent) ended() bool {
	select {
	case <-a.session.done:
		return true
	default:
		return false
	}
}

// startCall runs one call of the session in the background.
func (a *budgetAgent) startCall(ctx context.Context, result any) <-chan error {
	done := make(chan error, 1)
	go func() { done <- a.session.call(ctx, "fixture/large", map[string]any{}, result, nil) }()
	return done
}

func budgetReply(id uint64, result []byte) string {
	return fmt.Sprintf("{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":%s}\n", id, result)
}

// budgetResult returns a valid result object of exactly size bytes whose padding is mark.
func budgetResult(size int, mark byte) []byte {
	const shell = `{"pad":""}`
	return []byte(`{"pad":"` + strings.Repeat(string(mark), size-len(shell)) + `"}`)
}

// heldResult is the last reader of a reply: it holds the call inside its unmarshalling.
type heldResult struct {
	entered chan struct{}
	release chan struct{}
	got     []byte
}

func newHeldResult() *heldResult {
	return &heldResult{entered: make(chan struct{}), release: make(chan struct{})}
}

func (h *heldResult) UnmarshalJSON(data []byte) error {
	h.got = bytes.Clone(data)
	close(h.entered)
	<-h.release
	return nil
}

// frozenSessionResult rebuilds the positive case of TestSprint5ControlReplyBudget.
func frozenSessionResult(t *testing.T) []byte {
	t.Helper()
	choices, models := largeDescriptionModels(215)
	choices[214] = acpChoice(models[214].Id, strings.Repeat("L", 107))
	result, err := json.Marshal(acpFields{
		"sessionId":     acpFixtureSession,
		"configOptions": []acpFields{acpSelect("model", "model", models[0].Id, choices...)},
	})
	if err != nil || len(result) != 60_236 {
		t.Fatal("the frozen session result fixture does not have its 60,236 bytes")
	}
	return result
}

// TestSprint5AgentReplyBudget is the test of issue 1802. One count of the agent covers the read
// buffer, the lookahead, the growing record and every reply that is still being read.
func TestSprint5AgentReplyBudget(t *testing.T) {
	t.Parallel()
	t.Run("reader_and_lookahead_are_charged", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			a := newBudgetAgent(t)
			defer a.close()
			result := frozenSessionResult(t)
			var got json.RawMessage
			done := a.startCall(ctx, &got)
			a.write(budgetReply(a.request(), result))
			if err := <-done; err != nil || !bytes.Equal(got, result) {
				t.Fatal("the session did not deliver the frozen 60,236-byte result")
			}
			_, high := a.count()
			// 4,096 + 1,024 + 60,236 = 65,356 bytes, which is 180 bytes under the budget.
			if high < budgetFixed+len(result) {
				t.Errorf("the agent's count peaked at %d bytes, below the read buffer, the lookahead and the record (%d)",
					high, budgetFixed+len(result))
			}
			if high > outputBudget {
				t.Errorf("the agent's count peaked at %d bytes, above the budget of %d", high, outputBudget)
			}
		})
	})

	t.Run("reply_beyond_the_buffers_is_refused", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			a := newBudgetAgent(t)
			defer a.close()
			// 61,000 bytes fit the old record limit of 61,440, but not beside 5,120 buffered bytes.
			result := budgetResult(61_000, 'r')
			var got json.RawMessage
			done := a.startCall(ctx, &got)
			a.write(budgetReply(a.request(), result))
			if err := <-done; err == nil || len(got) != 0 {
				t.Error("a reply that does not fit beside the read buffer and the lookahead was accepted")
			}
			if _, high := a.count(); high > outputBudget {
				t.Errorf("the refused reply took the agent's count to %d bytes", high)
			}
		})
	})

	t.Run("reply_is_charged_until_its_last_reader_is_done", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			a := newBudgetAgent(t)
			defer a.close()
			result := budgetResult(40_000, 'a')
			held := newHeldResult()
			done := a.startCall(ctx, held)
			a.write(budgetReply(a.request(), result))
			<-held.entered
			synctest.Wait()
			if current, _ := a.count(); current < len(result) {
				t.Errorf("the agent's count held %d bytes while the caller still read the %d-byte reply", current, len(result))
			}
			close(held.release)
			if err := <-done; err != nil || !bytes.Equal(held.got, result) {
				t.Fatal("the held call did not finish with its reply")
			}
			synctest.Wait()
			if current, _ := a.count(); current > budgetFixed {
				t.Errorf("the agent's count kept %d bytes after the last reader of the reply was done", current)
			}
		})
	})

	t.Run("second_reply_is_refused_before_it_is_kept", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			a := newBudgetAgent(t)
			defer a.close()
			first := budgetResult(40_000, 'a')
			held := newHeldResult()
			done := a.startCall(ctx, held)
			id := a.request()
			a.write(budgetReply(id, first))
			<-held.entered
			synctest.Wait()
			kept, _ := a.count()
			if kept < len(first) {
				t.Errorf("the agent's count held %d bytes while the caller still read the first reply", kept)
			}

			// The second reply names its request after its result, so only the request's state can refuse it.
			a.resetHigh()
			second := budgetResult(40_000, 'b')
			a.write(fmt.Sprintf("{\"jsonrpc\":\"2.0\",\"result\":%s,\"id\":%d}\n", second, id))
			if _, high := a.count(); high > kept+acpLookahead {
				t.Errorf("the second reply to request %d took the agent's count from %d to %d bytes", id, kept, high)
			}
			if a.ended() {
				t.Fatal("a second reply to an answered request ended the session")
			}

			close(held.release)
			if err := <-done; err != nil || !bytes.Equal(held.got, first) {
				t.Fatal("the call did not finish with its first reply")
			}
			// The session still answers the next request with that request's own reply.
			next := budgetResult(64, 'c')
			var got json.RawMessage
			done = a.startCall(ctx, &got)
			a.write(budgetReply(a.request(), next))
			if err := <-done; err != nil || !bytes.Equal(got, next) {
				t.Error("the session did not answer the request after the second reply")
			}
		})
	})
}

// TestSprint5OutputRecordKeepsFrameLimit is the test of issue 1803. A session update whose
// record passes 32,768 bytes before its update kind is known takes the outcome of the output
// path: the record is dropped and the text that follows streams. A record held to the limit of
// a control reply instead asks for 61,440 bytes beside the reader and the record, and the output
// sender refuses the frame.
func TestSprint5OutputRecordKeepsFrameLimit(t *testing.T) {
	t.Parallel()
	const text = "text after a long tool identifier"
	identifier := strings.Repeat("i", 40_000)
	frame := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-session","update":{"toolCallId":"` +
		identifier + `","sessionUpdate":"agent_message_chunk","content":{"type":"text","text":` + outputJSON(text) + "}}}}\n"
	if len(frame) <= acpMaxRecord || len(frame) >= acpControlRecord || !json.Valid([]byte(frame)) {
		t.Fatal("the frame fixture is not between the output record limit and the control record limit")
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		var recorded outputEventRecorder
		var diagnostics []string
		var stops int
		var peak int
		opts := outputFixtureOptions(&recorded)
		opts.Diagnostic = func(note string) { diagnostics = append(diagnostics, note) }
		opts.StopGroup = func(context.Context) error {
			stops++
			return nil
		}
		opts.End = func(_ context.Context, reason linkv1.AgentReportReason) error {
			recorded.add(outputEnded(reason))
			return nil
		}
		opts.Credit = func(credit int) { peak = max(peak, credit) }
		err := RunOutput(ctx, bufio.NewReaderSize(strings.NewReader(frame), 4096), opts)
		if err != nil && !errors.Is(err, io.EOF) {
			t.Errorf("the output path refused the long update with %q", err)
		}
		if stops != 0 || len(diagnostics) != 0 {
			t.Errorf("the long update stopped the group %d times and produced %d diagnostics", stops, len(diagnostics))
		}
		if peak > outputBudget {
			t.Errorf("the long update took the output credit to %d bytes", peak)
		}
		requireOutputText(t, recorded.snapshot(), text, []int{len(text)}, []uint32{0})
	})
}
