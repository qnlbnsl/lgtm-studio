package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// Tests of the runner's reading of the adapter: tool content ahead of its update kind (issue
// 1742), a large reply and an unknown notification during a turn (1744), an append that the
// screening source refuses for a moment (1745), blank lines and a late header key (1778), and an
// answer of the reader beside a parked prompt write (1779).

// readingTool sums up how the output reader classified one tool call: its last revision and the
// whole output that its pieces carried.
type readingTool struct {
	last   *linkv1.OutputTool
	output string
	rows   int
}

func readingToolRows(t *testing.T, script string) readingTool {
	t.Helper()
	rows, _ := runOutputReports(t, 4096, script)
	var tool readingTool
	for _, row := range rows {
		switch part := row.GetPart().(type) {
		case *linkv1.ThreadOutput_Tool:
			tool.last = proto.CloneOf(part.Tool)
			tool.last.Revision = 0
		case *linkv1.ThreadOutput_ToolOutput:
			tool.output += part.ToolOutput.GetText()
		}
	}
	tool.rows = len(rows)
	return tool
}

// Issue 1742: a tool record is classified the same way in any order of its members. The pinned
// adapter writes the update kind first; another adapter may write a large content first.
func TestReadingToolContentBeforeKind(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("a line of the tool's output\n", 800)
	content := `"content":[{"type":"content","content":{"type":"text","text":` + outputJSON(text) + `}}]`
	details := `"title":"Read a file","kind":"read","status":"completed","locations":[{"path":"/work/notes.txt"}]`
	kindFirst := outputUpdate(`{"sessionUpdate":"tool_call","toolCallId":"call-1",` + details + `,` + content + `}`)
	kindLast := outputUpdate(`{"toolCallId":"call-1",` + content + `,` + details + `,"sessionUpdate":"tool_call"}`)

	want := readingToolRows(t, kindFirst)
	if want.last == nil || want.output != text {
		t.Fatal("the tool call with its kind first did not give a revision and its whole output")
	}
	got := readingToolRows(t, kindLast)
	if got.output != want.output {
		t.Errorf("the tool output read ahead of the kind has %d bytes, want %d", len(got.output), len(want.output))
	}
	if !proto.Equal(got.last, want.last) {
		t.Errorf("the last revision differs by member order:\n got %v\nwant %v", got.last, want.last)
	}
}

// Issue 1745: a refusal of an append that a retry can clear, such as a screening source that is
// unreadable for a moment, holds the output and keeps the agent.
func TestReadingUnavailableScreeningHoldsOutput(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		const text = "text that waits for its screening"
		var recorded outputEventRecorder
		attempts, stops := 0, 0
		opts := outputFixtureOptions(&recorded)
		opts.TryEmit = func(_ context.Context, event *linkv1.Event) (bool, error) {
			attempts++
			if attempts == 1 {
				return false, ErrScreeningUnavailable
			}
			recorded.add(event)
			return true, nil
		}
		opts.StopGroup = func(context.Context) error {
			stops++
			return nil
		}
		input := bufio.NewReaderSize(strings.NewReader(outputTextFrame(text)), 4096)
		err := RunOutput(ctx, input, opts)
		if stops != 0 || err != nil {
			t.Fatalf("the held append ended the agent: %d group stops, error %v", stops, err)
		}
		requireOutputText(t, recorded.snapshot(), text, []int{len(text)}, []uint32{0})
	})
}

// Issue 1745 in the runner: a keeper's report that the screening source refuses for a moment
// waits and is numbered, instead of ending the agent.
func TestReadingKeeperReportWaitsForScreening(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		attempts := 0
		r := &Runner{ctx: t.Context(), opts: Options{
			Emit: func(context.Context, *linkv1.Event) (uint64, error) {
				attempts++
				if attempts == 1 {
					return 0, ErrScreeningUnavailable
				}
				return 7, nil
			},
		}}
		event := &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
			AgentId: runnerAgent, StartId: runnerStart, RunId: runnerRun, Turn: 1,
		}}}
		number, err := r.emitTaken(&lead{agent: runnerAgent, id: runnerStart}, event, keeperTakenMark{})
		if err != nil || number != 7 || attempts != 2 {
			t.Fatalf("the keeper's report got number %d and error %v after %d attempts, want 7 after 2", number, err, attempts)
		}
	})
}

// readingSession is a session of a harness without a start report, whose adapter side the test
// plays through two pipes.
type readingSession struct {
	session *acpSession
	input   *io.PipeReader
	output  *io.PipeWriter
}

func newReadingSession(t *testing.T) readingSession {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = folder.Close() })
	inputReader, inputWriter := io.Pipe()
	outputReader, outputWriter := io.Pipe()
	s := &acpSession{
		process: &guardProcess{Input: inputWriter, Output: outputReader},
		dir:     folder, harness: codexHarness, id: outputSession, ready: true,
		writer: make(chan struct{}, 1), done: make(chan struct{}), drained: make(chan struct{}),
	}
	go s.read()
	return readingSession{session: s, input: inputReader, output: outputWriter}
}

func (r readingSession) close() {
	_ = r.output.Close()
	_ = r.input.Close()
	<-r.session.drained
	r.session.mu.Lock()
	pending := r.session.pending
	r.session.mu.Unlock()
	if pending != nil && pending.output != nil {
		pending.output.discard()
	}
}

// send writes frames as the adapter and reports whether the session's reader took them all.
func (r readingSession) send(frames string) bool {
	written := make(chan error, 1)
	go func() { _, err := io.WriteString(r.output, frames); written <- err }()
	synctest.Wait()
	select {
	case err := <-written:
		return err == nil
	default:
		return false
	}
}

// Issue 1778: a blank line between frames is no frame and ends nothing.
func TestReadingBlankLinesBetweenFrames(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newReadingSession(t)
		defer r.close()
		notice := `{"jsonrpc":"2.0","method":"_fixture/notice","params":{}}` + "\n"
		if !r.send("\n" + notice + "\r\n\n" + notice + " \t\n") {
			t.Fatal("the session's reader did not take the frames around the blank lines")
		}
		select {
		case <-r.session.done:
			t.Fatal("a blank line between frames ended the session")
		default:
		}
	})
}

// Issue 1778: a frame whose discriminating key comes after more than the reader's buffer of small
// fields is classified by the control reader. A reply of a call reaches its caller.
func TestReadingLateHeaderKey(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newReadingSession(t)
		defer r.close()
		var filler strings.Builder
		for i := 0; filler.Len() < 2*acpReaderSize; i++ {
			filler.WriteString(`"f` + strings.Repeat("0", 3) + `":0,`)
		}
		update := `{"jsonrpc":"2.0",` + filler.String() + `"method":"session/update","params":{"sessionId":"` + outputSession +
			`","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"late"}}}}` + "\n"
		if !r.send(update) {
			t.Fatal("the session's reader did not take the update with its method after the buffer")
		}
		requests := bufio.NewReader(r.input)
		replied := make(chan error, 1)
		go func() {
			var result json.RawMessage
			replied <- r.session.call(t.Context(), "_fixture/ask", map[string]string{}, &result, nil)
		}()
		line, err := requests.ReadBytes('\n')
		var request struct {
			ID uint64 `json:"id"`
		}
		if err != nil || json.Unmarshal(line, &request) != nil || request.ID == 0 {
			t.Fatal("the session did not write the call")
		}
		reply := `{"jsonrpc":"2.0",` + filler.String() + `"id":` + jsonNumber(request.ID) + `,"result":{"answer":true}}` + "\n"
		if !r.send(reply) {
			t.Fatal("the session's reader did not take the reply with its identifier after the buffer")
		}
		synctest.Wait()
		select {
		case err := <-replied:
			if err != nil {
				t.Fatalf("the call with a late reply identifier failed: %v", err)
			}
		default:
			t.Fatal("the reply with its identifier after the buffer did not reach the call")
		}
	})
}

func jsonNumber(n uint64) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}

// promptTurn writes a prompt in the background and returns the frame that the adapter read and the
// turn's outcome channel.
func (r readingSession) promptTurn(t *testing.T, recorded *outputEventRecorder) (uint64, <-chan linkv1.TurnOutcome) {
	t.Helper()
	opts := outputFixtureOptions(recorded)
	opts.SessionID = ""
	type prompted struct {
		turn <-chan linkv1.TurnOutcome
		err  error
	}
	done := make(chan prompted, 1)
	go func() {
		turn, err := r.session.prompt(t.Context(), "Goal.", opts)
		done <- prompted{turn, err}
	}()
	line, err := bufio.NewReader(r.input).ReadBytes('\n')
	var request struct {
		ID     uint64 `json:"id"`
		Method string `json:"method"`
	}
	if err != nil || json.Unmarshal(line, &request) != nil || request.Method != "session/prompt" {
		t.Fatal("the session did not write the prompt")
	}
	result := <-done
	if result.err != nil {
		t.Fatalf("the prompt failed: %v", result.err)
	}
	return request.ID, result.turn
}

// Issue 1744: during a turn, a reply of 100,000 bytes to another request and an unknown
// notification with more than 8,000 bytes of parameters never reach the output reader; the turn
// goes on and ends normally.
func TestReadingLargeReplyAndUnknownNotice(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newReadingSession(t)
		defer r.close()
		var recorded outputEventRecorder
		id, turn := r.promptTurn(t, &recorded)

		large := `{"jsonrpc":"2.0","id":9999,"result":{"blob":"` + strings.Repeat("r", 100000) + `"}}` + "\n"
		notice := `{"jsonrpc":"2.0","method":"_fixture/unknown","params":{"blob":"` + strings.Repeat("n", 10000) + `"}}` + "\n"
		const text = "text after the large frames"
		finish := `{"jsonrpc":"2.0","id":` + jsonNumber(id) + `,"result":{"stopReason":"end_turn"}}` + "\n"
		if !r.send(large + notice + outputTextFrame(text) + finish) {
			t.Fatal("the session's reader did not take the large frames of the turn")
		}
		select {
		case outcome := <-turn:
			if outcome != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
				t.Fatalf("the turn ended with %v, want finished", outcome)
			}
		case <-time.After(time.Minute):
			t.Fatal("the turn did not end")
		}
		requireOutputText(t, recorded.snapshot(), text, []int{len(text)}, []uint32{0})
	})
}

// Issue 1779: while a prompt write is parked on an input that the adapter does not drain, the
// reader answers a request of the adapter without waiting for that write, and goes on draining the
// adapter's output. The answer is written once the input drains.
func TestReadingReplyBesideParkedPrompt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newReadingSession(t)
		defer r.close()
		var recorded outputEventRecorder
		opts := outputFixtureOptions(&recorded)
		opts.SessionID = ""
		prompted := make(chan error, 1)
		go func() {
			_, err := r.session.prompt(t.Context(), "Goal.", opts)
			prompted <- err
		}()
		synctest.Wait()
		// Nothing reads the input, so the prompt write holds the writer.
		ask := `{"jsonrpc":"2.0","id":"ask-1","method":"_fixture/ask","params":{}}` + "\n"
		notice := `{"jsonrpc":"2.0","method":"_fixture/notice","params":{}}` + "\n"
		if !r.send(ask) {
			t.Fatal("the session's reader did not take the request")
		}
		if !r.send(notice) {
			t.Fatal("the session's reader stopped draining the adapter's output behind the parked prompt")
		}

		requests := bufio.NewReader(r.input)
		var methods []string
		var answered bool
		for range 2 {
			line, err := requests.ReadBytes('\n')
			if err != nil {
				t.Fatal("the session did not write the prompt and the answer once the input drained")
			}
			var frame struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Error  *struct {
					Code int `json:"code"`
				} `json:"error"`
			}
			if json.Unmarshal(line, &frame) != nil {
				t.Fatal("the session wrote a frame that is no JSON")
			}
			methods = append(methods, frame.Method)
			answered = answered || string(frame.ID) == `"ask-1"` && frame.Error != nil && frame.Error.Code == -32601
		}
		if methods[0] != "session/prompt" || !answered {
			t.Fatalf("the session wrote %q, want the prompt and then the answer to the request", methods)
		}
		if err := <-prompted; err != nil {
			t.Fatalf("the prompt failed: %v", err)
		}
	})
}
