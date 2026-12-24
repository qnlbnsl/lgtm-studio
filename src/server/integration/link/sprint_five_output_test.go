package linktest

// Item 4 of the plan go-s5-stack-checks proves replay, backpressure and the
// filtered output boundary on the real server, the real runner and the
// scripted agent. The paired scenarios stop with one marked skip until the
// parts they wait for land. The controls under "Control" run today.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	bolt "go.etcd.io/bbolt"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

const (
	// The design fixes 16 kibibytes for one text piece and 32 kibibytes for one item.
	sprintFiveOutputPieceBytes = 16 << 10
	sprintFiveOutputItemBytes  = 32 << 10
	// The small buffer of the pressure scenarios admits the largest event of the scenario.
	sprintFiveOutputSmallBuffer = 48 << 10
	// The ordinary scenarios use a buffer that never fills.
	sprintFiveOutputLargeBuffer = 1 << 20
	// The largest encoded event of these scenarios is one full piece and its identities.
	sprintFiveOutputEventAllowance = 17 << 10
	// The pressure prefix exceeds the buffer, the runner's 64 kibibytes and a pipe.
	sprintFiveOutputPressureFrames     = 40
	sprintFiveOutputPressureFrameBytes = 8 << 10

	sprintFiveOutputSession   = "fixture-session"
	sprintFiveOutputUnread    = "UNREAD-SUFFIX-"
	sprintFiveOutputSafeHead  = "safe-head "
	sprintFiveOutputSafeTail  = " safe-tail"
	sprintFiveOutputSafeLabel = "Fixture model"
	sprintFiveOutputToolHead  = "Read "
	sprintFiveOutputToolTail  = " safely"
	sprintFiveOutputRefusal   = "The folder path cannot be used."
	sprintFiveOutputBackoff   = "output-backpressured"
	sprintFiveOutputAccepted  = "output-accepted"
)

// Invented readable sign-in values. They are synthetic fixture data.
var (
	sprintFiveOutputFirstSignIn  = [2]string{"fixture-signin-access-7f3c9e2b4d1a", "fixture-signin-refresh-5b8d0c6e2f41"}
	sprintFiveOutputSecondSignIn = [2]string{"fixture-signin-access-rotated-93ae17", "fixture-signin-refresh-rotated-c04d58"}
)

func TestSprintFiveOutput(t *testing.T) {
	t.Parallel()
	t.Run("Control", func(t *testing.T) {
		t.Parallel()
		t.Run("Pieces", parallel(testSprintFiveOutputPieceControl))
		t.Run("BoundaryScript", parallel(testSprintFiveOutputBoundaryScript))
		t.Run("PressureScript", parallel(testSprintFiveOutputPressureScript))
		t.Run("Tap", parallel(testSprintFiveOutputTapControl))
		t.Run("Buffer", parallel(testSprintFiveOutputBufferControl))
	})
	t.Run("AppliedAckLost", parallel(testSprintFiveOutputAppliedAckLost))
	t.Run("PieceAndItemBoundary", parallel(testSprintFiveOutputPieceAndItemBoundary))
	t.Run("BackpressureThenDrain", func(t *testing.T) { t.Parallel(); testSprintFiveOutputPressure(t, false) })
	t.Run("StopWhileFull", func(t *testing.T) { t.Parallel(); testSprintFiveOutputPressure(t, true) })
}

func TestSprintFiveOutputFilter(t *testing.T) {
	t.Parallel()
	t.Run("Control", func(t *testing.T) {
		t.Parallel()
		t.Run("Planted", parallel(testSprintFiveOutputPlantedControl))
		t.Run("FilterScript", parallel(testSprintFiveOutputFilterScript))
	})
	t.Run("DisplayAndPath", parallel(testSprintFiveOutputDisplayAndPath))
	t.Run("Rotation", parallel(testSprintFiveOutputRotation))
}

// The scenario texts. Each is fixed so that the expected observations are frozen with the test.

func sprintFiveOutputCaseA() string {
	return strings.Repeat("a", sprintFiveOutputPieceBytes-1) + "\U0001F600" + "b"
}

func sprintFiveOutputCaseB() string {
	return strings.Repeat("c", sprintFiveOutputItemBytes-1) + "\U0001F600" + "d"
}

const (
	sprintFiveOutputTimerHead = "timer head \U0001F600"
	sprintFiveOutputTimerTail = "\U0001F600 timer tail"
)

// The filler holds no character that begins a token or an escape. A runner that reconnects learns a
// new token, and it masks the end of a piece that could still grow into that token.
func sprintFiveOutputPrefix() []string {
	const filler = "!$()*,.:;?@^{|}~"
	frames := make([]string, sprintFiveOutputPressureFrames)
	for i := range frames {
		label := fmt.Sprintf("[%03d]", i)
		frames[i] = label + strings.Repeat(string(filler[i%len(filler)]), sprintFiveOutputPressureFrameBytes-len(label))
	}
	return frames
}

func sprintFiveOutputSuffix() []string {
	return []string{
		strings.Repeat(sprintFiveOutputUnread+"one ", 64),
		strings.Repeat(sprintFiveOutputUnread+"two ", 64),
	}
}

// A safe head long enough that the filter's holdback of a possible secret
// continuation leaves a visible flushed piece before the split token.
func sprintFiveOutputVisibleHead() string {
	return sprintFiveOutputSafeHead + strings.Repeat("visible control text ", 100)
}

// sprintFiveScenario builds a scenario in the Runner's grammar with markers in a private directory.
type sprintFiveScenario struct {
	marks string
	steps []string
}

func sprintFiveJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal("Could not encode a scenario value.")
	}
	return string(encoded)
}

func sprintFiveOutputConfigOptions(mode, model, effort string) string {
	return fmt.Sprintf(`[`+
		`{"id":"mode","name":"Mode","category":"mode","type":"select","currentValue":%q,"options":[{"value":"auto","name":"Auto"},{"value":"plan","name":"Plan"}]},`+
		`{"id":"model","name":"Model","category":"model","type":"select","currentValue":%q,"options":[{"value":"standard","name":"Standard"},{"value":"claude-opus-5-5","name":"Fixture model"}]},`+
		`{"id":"effort","name":"Effort","category":"thought_level","type":"select","currentValue":%q,"options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}`+
		`]`, mode, model, effort)
}

// newSprintFiveScenario repeats the A1 handshake of item 2 with markers in a
// private directory and records the agent's group through a passive child.
func newSprintFiveScenario(t *testing.T, marks, checkout, goal string) *sprintFiveScenario {
	t.Helper()
	s := &sprintFiveScenario{marks: marks}
	s.add(t, `{"expect_method":"initialize"}`)
	s.mark(t, "initialized")
	s.add(t, `{"write_frame":{"jsonrpc":"2.0","result":{"protocolVersion":1}},"reply_to_last_request":true}`)
	s.add(t, `{"expect_method":"session/new","expect_params":%s}`, sprintFiveJSON(t, sprintFiveSessionNew(checkout)))
	s.add(t, `{"spawn_child":%s}`, sprintFiveJSON(t, s.path("child.json")))
	s.mark(t, "session-open")
	s.add(t, `{"write_frame":{"jsonrpc":"2.0","result":{"sessionId":%q,"configOptions":%s}},"reply_to_last_request":true}`,
		sprintFiveOutputSession, sprintFiveOutputConfigOptions("auto", "standard", "low"))
	for _, option := range []struct{ id, value, marker, mode, model, effort string }{
		{"mode", "plan", "mode-set", "plan", "standard", "low"},
		{"model", "claude-opus-5-5", "model-set", "plan", "claude-opus-5-5", "low"},
		{"effort", "high", "effort-set", "plan", "claude-opus-5-5", "high"},
	} {
		s.add(t, `{"expect_method":"session/set_config_option","expect_params":{"sessionId":%q,"configId":%q,"value":%q}}`,
			sprintFiveOutputSession, option.id, option.value)
		s.mark(t, option.marker)
		s.add(t, `{"write_frame":{"jsonrpc":"2.0","result":{"configOptions":%s}},"reply_to_last_request":true}`,
			sprintFiveOutputConfigOptions(option.mode, option.model, option.effort))
	}
	s.prompt(t, goal, "goal-read")
	return s
}

func (s *sprintFiveScenario) path(name string) string { return filepath.Join(s.marks, name) }

func (s *sprintFiveScenario) add(t *testing.T, format string, args ...any) {
	t.Helper()
	step := fmt.Sprintf(format, args...)
	if !json.Valid([]byte(step)) {
		t.Fatal("A scenario step is not valid JSON.")
	}
	s.steps = append(s.steps, step)
}

func (s *sprintFiveScenario) mark(t *testing.T, name string) {
	s.add(t, `{"mark_file":%s}`, sprintFiveJSON(t, s.path(name)))
}

func (s *sprintFiveScenario) wait(t *testing.T, name string) {
	s.add(t, `{"wait_file":%s}`, sprintFiveJSON(t, s.path(name)))
}

func (s *sprintFiveScenario) prompt(t *testing.T, text, marker string) {
	s.add(t, `{"expect_method":"session/prompt","expect_params":{"sessionId":%q,"prompt":[{"type":"text","text":%s}]}}`,
		sprintFiveOutputSession, sprintFiveJSON(t, text))
	s.mark(t, marker)
}

func (s *sprintFiveScenario) text(t *testing.T, text string) {
	s.add(t, `{"write_frame":{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":%s}}}}}`,
		sprintFiveOutputSession, sprintFiveJSON(t, text))
}

func (s *sprintFiveScenario) tool(t *testing.T, id, title string) {
	s.add(t, `{"write_frame":{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":%q,"update":{"sessionUpdate":"tool_call","toolCallId":%q,"title":%s,"status":"in_progress"}}}}`,
		sprintFiveOutputSession, id, sprintFiveJSON(t, title))
}

func (s *sprintFiveScenario) endTurn(t *testing.T, marker string) {
	s.add(t, `{"write_frame":{"jsonrpc":"2.0","result":{"stopReason":"end_turn"}},"reply_to_last_request":true}`)
	s.mark(t, marker)
}

// encode ends the scenario behind the finish file that cleanup writes, so a
// stray agent exits on its own.
func (s *sprintFiveScenario) encode(t *testing.T) []byte {
	t.Helper()
	steps := append(slices.Clone(s.steps), fmt.Sprintf(`{"wait_file":%s}`, sprintFiveJSON(t, s.path("finish"))), `{"exit":0}`)
	return []byte(`{"steps":[` + strings.Join(steps, ",") + `]}`)
}

// The four lead scenarios. The direct controls drive the same bytes.

// sprintFiveOutputAckFirst is the first text of the acknowledgement scenario, which the agent writes before it waits
// for the test. It ends in an emoji, which only a raw key can begin with, by a chance of 2^-32, so that the output
// filter does not hold its end while the agent waits (issue 1837). A final space was held whenever a raw machine key
// began with a space.
const sprintFiveOutputAckFirst = "retained answer before the restart, \U0001F600"

func sprintFiveOutputAckScenario(t *testing.T, marks, checkout string) *sprintFiveScenario {
	s := newSprintFiveScenario(t, marks, checkout, "paired output goal")
	s.text(t, sprintFiveOutputAckFirst)
	s.mark(t, "first-written")
	s.wait(t, "release-second")
	s.text(t, "and the answer after it")
	s.endTurn(t, "turn-finished")
	return s
}

func sprintFiveOutputBoundaryScenario(t *testing.T, marks, checkout string) *sprintFiveScenario {
	s := newSprintFiveScenario(t, marks, checkout, "paired boundary goal")
	s.text(t, sprintFiveOutputCaseA())
	s.endTurn(t, "first-finished")
	s.prompt(t, "paired boundary second", "second-read")
	s.text(t, sprintFiveOutputCaseB())
	s.endTurn(t, "second-finished")
	s.prompt(t, "paired boundary third", "third-read")
	s.text(t, sprintFiveOutputTimerHead)
	s.mark(t, "timer-head-written")
	s.wait(t, "release-timer-tail")
	s.text(t, sprintFiveOutputTimerTail)
	s.endTurn(t, "third-finished")
	return s
}

func sprintFiveOutputPressureScenario(t *testing.T, marks, checkout string) *sprintFiveScenario {
	s := newSprintFiveScenario(t, marks, checkout, "paired pressure goal")
	s.wait(t, "release-output")
	for _, frame := range sprintFiveOutputPrefix() {
		s.text(t, frame)
	}
	s.mark(t, "prefix-written")
	s.wait(t, "release-suffix")
	for _, frame := range sprintFiveOutputSuffix() {
		s.text(t, frame)
	}
	s.endTurn(t, "turn-finished")
	return s
}

func sprintFiveOutputDisplayScenario(t *testing.T, marks, checkout, token, refresh string) *sprintFiveScenario {
	half := len(token) / 2
	s := newSprintFiveScenario(t, marks, checkout, "paired filter goal")
	s.text(t, sprintFiveOutputVisibleHead()+token[:half])
	s.mark(t, "token-head-written")
	s.wait(t, "release-token-tail")
	s.text(t, token[half:]+sprintFiveOutputSafeTail)
	s.tool(t, "fixture-tool", sprintFiveOutputToolHead+refresh+sprintFiveOutputToolTail)
	s.endTurn(t, "turn-finished")
	return s
}

func sprintFiveOutputRotationScenario(t *testing.T, marks, checkout, token string) *sprintFiveScenario {
	s := newSprintFiveScenario(t, marks, checkout, "paired rotation goal")
	// The filter holds a text end that can begin a registered secret until the agent writes on, and the
	// connection token and the machine key begin with a random letter (issue 1836). Only a raw key can
	// begin with the final emoji, by a chance of 2^-32, so " first-tail" crosses before the turn goes on.
	s.text(t, sprintFiveOutputVisibleHead()+"first-agent "+sprintFiveOutputFirstSignIn[0]+" first-tail\U0001F600")
	s.mark(t, "first-written")
	s.wait(t, "release-rotated")
	s.text(t, "rotated "+sprintFiveOutputSecondSignIn[0]+" "+sprintFiveOutputSecondSignIn[1]+" "+
		sprintFiveOutputFirstSignIn[1]+" "+token+" rotated-tail")
	s.endTurn(t, "turn-finished")
	return s
}

// The description script reports one model whose label may carry a planted value.
func sprintFiveOutputDescribe(t *testing.T, marks, label string) []byte {
	t.Helper()
	s := &sprintFiveScenario{marks: marks}
	s.add(t, `{"expect_method":"initialize"}`)
	s.add(t, `{"write_frame":{"jsonrpc":"2.0","result":{"protocolVersion":1}},"reply_to_last_request":true}`)
	s.add(t, `{"expect_method":"session/new"}`)
	s.mark(t, "described")
	s.add(t, `{"write_frame":{"jsonrpc":"2.0","result":{"sessionId":"describe-session","configOptions":[`+
		`{"id":"mode","name":"Mode","category":"mode","type":"select","currentValue":"auto","options":[{"value":"auto","name":"Auto"},{"value":"plan","name":"Plan"}]},`+
		`{"id":"model","name":"Model","category":"model","type":"select","currentValue":"claude-opus-5-5","options":[{"value":"claude-opus-5-5","name":%s}]},`+
		`{"id":"effort","name":"Effort","category":"thought_level","type":"select","currentValue":"low","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}`+
		`]}},"reply_to_last_request":true}`, sprintFiveJSON(t, label))
	return s.encode(t)
}

// sprintFiveExpectedPieces splits the filtered text of one continuous answer,
// flushed at once, the way the design fixes: a piece holds at most 16 kibibytes,
// an item at most 32 kibibytes, and a cut falls only between two characters.
type sprintFiveOutputPiece struct {
	item     int
	position uint32
	length   int
}

func sprintFiveExpectedPieces(text string) []sprintFiveOutputPiece {
	var pieces []sprintFiveOutputPiece
	item, itemBytes, start, pieceBytes := 0, 0, 0, 0
	closePiece := func() {
		if pieceBytes > 0 {
			pieces = append(pieces, sprintFiveOutputPiece{item, uint32(start), pieceBytes})
			start, pieceBytes = itemBytes, 0
		}
	}
	for _, r := range text {
		size := utf8.RuneLen(r)
		if itemBytes+size > sprintFiveOutputItemBytes {
			closePiece()
			item, itemBytes, start = item+1, 0, 0
		} else if pieceBytes+size > sprintFiveOutputPieceBytes {
			closePiece()
		}
		itemBytes += size
		pieceBytes += size
	}
	closePiece()
	return pieces
}

func testSprintFiveOutputPieceControl(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want []sprintFiveOutputPiece
	}{
		{"FourByteAtPieceEdge", sprintFiveOutputCaseA(), []sprintFiveOutputPiece{{0, 0, 16_383}, {0, 16_383, 5}}},
		{"FourByteAtItemEdge", sprintFiveOutputCaseB(), []sprintFiveOutputPiece{{0, 0, 16_384}, {0, 16_384, 16_383}, {1, 0, 5}}},
		{"Short", sprintFiveOutputTimerHead, []sprintFiveOutputPiece{{0, 0, len(sprintFiveOutputTimerHead)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := sprintFiveExpectedPieces(tc.text)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("The expected pieces were %v, want %v.", got, tc.want)
			}
			rest := tc.text
			for _, piece := range got {
				if !utf8.ValidString(rest[:piece.length]) {
					t.Fatal("An expected piece ends inside a character.")
				}
				rest = rest[piece.length:]
			}
			if rest != "" {
				t.Fatal("The expected pieces do not cover the whole text.")
			}
		})
	}
}

// The direct driver plays a scenario without the runner. It reads a frame only
// when asked, so an unread frame keeps the agent's pipe full.
type sprintFiveDirect struct {
	t       *testing.T
	marks   string
	stdin   io.WriteCloser
	want    chan struct{}
	frames  chan []byte
	done    chan struct{}
	status  error
	request int
	// checkout is the working directory of session/new that each start report names.
	checkout string
}

type sprintFiveDirectFrame struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
	Params  struct {
		SessionID string          `json:"sessionId"`
		Message   json.RawMessage `json:"message"`
		Update    struct {
			Kind    string `json:"sessionUpdate"`
			ToolID  string `json:"toolCallId"`
			Title   string `json:"title"`
			Status  string `json:"status"`
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	} `json:"params"`
}

func buildSprintFiveOutputAgent(t *testing.T) string {
	t.Helper()
	agent := filepath.Join(t.TempDir(), "scripted-agent")
	ctx, cancel := fixtureContext(t, 2*time.Minute)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", agent, "../../../runner/runnertest/testdata/scripted-agent")
	build.Env = append(os.Environ(), "GOPROXY=off")
	if build.Run() != nil {
		t.Fatal("Could not build the scripted agent.")
	}
	return agent
}

func startSprintFiveDirect(t *testing.T, agent string, scenario []byte, marks, cwd string) *sprintFiveDirect {
	t.Helper()
	path := filepath.Join(t.TempDir(), "direct.json")
	if os.WriteFile(path, scenario, 0o600) != nil {
		t.Fatal("Could not write the private agent scenario.")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cmd := exec.CommandContext(ctx, agent, path)
	cmd.Dir = cwd
	cmd.Env = []string{}
	// The agent and its passive child share a group that this test owns.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return unix.Kill(-cmd.Process.Pid, unix.SIGKILL) }
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal("Could not open the scripted agent input.")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal("Could not open the scripted agent output.")
	}
	if cmd.Start() != nil {
		t.Fatal("Could not start the scripted agent.")
	}
	group := cmd.Process.Pid
	d := &sprintFiveDirect{t: t, marks: marks, stdin: stdin, want: make(chan struct{}), frames: make(chan []byte), done: make(chan struct{})}
	go func() {
		reader := bufio.NewReader(stdout)
		for range d.want {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				close(d.frames)
				break
			}
			d.frames <- line
		}
	}()
	go func() {
		d.status = cmd.Wait()
		close(d.done)
	}()
	t.Cleanup(func() {
		_ = os.WriteFile(filepath.Join(marks, "finish"), nil, 0o600)
		_ = stdin.Close()
		cancel()
		receive(t, d.done, "the direct scripted agent to exit")
		close(d.want)
		// The passive child stays in the group that this test created and verified.
		if group > 1 && group != unix.Getpgrp() {
			_ = unix.Kill(-group, unix.SIGKILL)
		}
	})
	return d
}

func (d *sprintFiveDirect) next() sprintFiveDirectFrame {
	d.t.Helper()
	select {
	case d.want <- struct{}{}:
	case <-time.After(fixtureWait(d.t, 15*time.Second)):
		d.t.Fatal("Timed out asking for the next scripted frame.")
	}
	raw, ok := <-d.frames
	var frame sprintFiveDirectFrame
	if !ok || json.Unmarshal(raw, &frame) != nil || frame.Version != "2.0" || frame.Error != nil {
		d.t.Fatal("The agent did not emit a valid scripted frame.")
	}
	return frame
}

func (d *sprintFiveDirect) send(method, marker string, params any) string {
	d.t.Helper()
	d.request++
	id := fmt.Sprintf("request-%d", d.request)
	encoded, err := json.Marshal(params)
	if err != nil {
		d.t.Fatal("Could not encode the scripted request.")
	}
	if _, err := fmt.Fprintf(d.stdin, "{\"jsonrpc\":\"2.0\",\"id\":%q,\"method\":%q,\"params\":%s}\n", id, method, encoded); err != nil {
		d.t.Fatal("Could not write the scripted request.")
	}
	if marker != "" {
		waitForSprintFiveMarker(d.t, d.marks, marker, d.done)
	}
	return id
}

func (d *sprintFiveDirect) reply(id string) sprintFiveDirectFrame {
	d.t.Helper()
	frame := d.next()
	var got string
	if json.Unmarshal(frame.ID, &got) != nil || got != id || frame.Method != "" || frame.Result == nil {
		d.t.Fatal("The scripted agent did not echo the request identifier in its reply.")
	}
	return frame
}

// handshake plays the A1 prelude and returns the identifier of the goal prompt.
func (d *sprintFiveDirect) handshake(checkout, goal string) string {
	d.t.Helper()
	d.reply(d.send("initialize", "initialized", map[string]int{"protocolVersion": 1}))
	d.reply(d.send("session/new", "session-open", sprintFiveSessionNew(checkout)))
	d.checkout = checkout
	for _, option := range []struct{ id, value, marker string }{
		{"mode", "plan", "mode-set"}, {"model", "claude-opus-5-5", "model-set"}, {"effort", "high", "effort-set"},
	} {
		d.reply(d.send("session/set_config_option", option.marker, map[string]string{
			"sessionId": sprintFiveOutputSession, "configId": option.id, "value": option.value,
		}))
	}
	return d.prompt(goal, "goal-read")
}

func (d *sprintFiveDirect) prompt(text, marker string) string {
	d.t.Helper()
	id := d.send("session/prompt", marker, map[string]any{
		"sessionId": sprintFiveOutputSession,
		"prompt":    []map[string]string{{"type": "text", "text": text}},
	})
	// The start report follows each prompt (decision 41).
	report := d.next()
	requireSprintFiveStartReport(d.t, report.Method, report.Params.SessionID, report.Params.Message, sprintFiveOutputSession, d.checkout)
	return id
}

func (d *sprintFiveDirect) chunk() string {
	d.t.Helper()
	frame := d.next()
	update := frame.Params.Update
	if frame.Method != "session/update" || frame.ID != nil || frame.Params.SessionID != sprintFiveOutputSession ||
		update.Kind != "agent_message_chunk" || update.Content.Type != "text" {
		d.t.Fatal("The agent did not emit an answer chunk.")
	}
	return update.Content.Text
}

func (d *sprintFiveDirect) endTurn(id, marker string) {
	d.t.Helper()
	var result struct {
		StopReason string `json:"stopReason"`
	}
	if json.Unmarshal(d.reply(id).Result, &result) != nil || result.StopReason != "end_turn" {
		d.t.Fatal("The scripted turn did not end.")
	}
	waitForSprintFiveMarker(d.t, d.marks, marker, d.done)
}

func (d *sprintFiveDirect) release(name string) {
	d.t.Helper()
	if os.WriteFile(filepath.Join(d.marks, name), nil, 0o600) != nil {
		d.t.Fatal("Could not release the scripted stage.")
	}
}

func (d *sprintFiveDirect) finish() {
	d.t.Helper()
	d.release("finish")
	receive(d.t, d.done, "the scripted agent to finish")
	if d.status != nil {
		d.t.Fatal("The scripted agent did not exit successfully.")
	}
}

func sprintFiveOutputMarkerAbsent(t *testing.T, marks, name string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(marks, name))
	return errors.Is(err, os.ErrNotExist)
}

func requireSprintFiveOutputChild(t *testing.T, marks string, done <-chan struct{}) sprintFiveGroup {
	t.Helper()
	waitForSprintFiveMarker(t, marks, "child.json", done)
	return readSprintFiveGroup(t, filepath.Join(marks, "child.json"))
}

func testSprintFiveOutputBoundaryScript(t *testing.T) {
	agent := buildSprintFiveOutputAgent(t)
	marks, checkout := t.TempDir(), t.TempDir()
	d := startSprintFiveDirect(t, agent, sprintFiveOutputBoundaryScenario(t, marks, checkout).encode(t), marks, checkout)
	first := d.handshake(checkout, "paired boundary goal")
	group := requireSprintFiveOutputChild(t, marks, d.done)
	if !sprintFiveGroupAlive(group.PGID) {
		t.Fatal("The passive child did not record a live process group.")
	}
	if d.chunk() != sprintFiveOutputCaseA() {
		t.Fatal("The first boundary turn did not emit its exact bytes.")
	}
	d.endTurn(first, "first-finished")
	second := d.prompt("paired boundary second", "second-read")
	if d.chunk() != sprintFiveOutputCaseB() {
		t.Fatal("The second boundary turn did not emit its exact bytes.")
	}
	d.endTurn(second, "second-finished")
	third := d.prompt("paired boundary third", "third-read")
	if d.chunk() != sprintFiveOutputTimerHead {
		t.Fatal("The timer turn did not emit its head.")
	}
	waitForSprintFiveMarker(t, marks, "timer-head-written", d.done)
	if !sprintFiveOutputMarkerAbsent(t, marks, "third-finished") {
		t.Fatal("The timer turn finished before its tail was released.")
	}
	d.release("release-timer-tail")
	if d.chunk() != sprintFiveOutputTimerTail {
		t.Fatal("The timer turn did not emit its tail after the release.")
	}
	d.endTurn(third, "third-finished")
	d.finish()
}

func testSprintFiveOutputPressureScript(t *testing.T) {
	agent := buildSprintFiveOutputAgent(t)
	marks, checkout := t.TempDir(), t.TempDir()
	d := startSprintFiveDirect(t, agent, sprintFiveOutputPressureScenario(t, marks, checkout).encode(t), marks, checkout)
	goal := d.handshake(checkout, "paired pressure goal")
	requireSprintFiveOutputChild(t, marks, d.done)
	d.release("release-output")
	// The prefix is larger than a pipe, so an unread prefix keeps the script
	// parked before its marker. The window only guards an early marker.
	requireSprintFiveBarrier(t, nil, marks, "prefix-written")
	prefix := sprintFiveOutputPrefix()
	for i, want := range prefix {
		if d.chunk() != want {
			t.Fatalf("The pressure prefix differed at frame %d.", i+1)
		}
	}
	waitForSprintFiveMarker(t, marks, "prefix-written", d.done)
	requireSprintFiveBarrier(t, nil, marks, "turn-finished")
	d.release("release-suffix")
	for i, want := range sprintFiveOutputSuffix() {
		if d.chunk() != want {
			t.Fatalf("The released suffix differed at frame %d.", i+1)
		}
	}
	d.endTurn(goal, "turn-finished")
	d.finish()
}

// sprintFiveGroup is the identity the passive child writes.
type sprintFiveGroup struct {
	PID  int `json:"pid"`
	PGID int `json:"pgid"`
}

func readSprintFiveGroup(t *testing.T, path string) sprintFiveGroup {
	t.Helper()
	var group sprintFiveGroup
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &group) != nil || group.PID <= 1 || group.PGID <= 1 {
		t.Fatal("The passive child did not record its identity.")
	}
	return group
}

// sprintFiveGroupAlive probes a group with signal zero, which delivers nothing.
func sprintFiveGroupAlive(pgid int) bool {
	err := unix.Kill(-pgid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}

// sprintFiveOutputTap sits between the relay and the server and keeps a clone
// of each numbered event and each Welcome mark of each leg.
type sprintFiveOutputTap struct {
	linkv1connect.UnimplementedLinkServiceHandler
	upstream linkv1connect.LinkServiceClient
	client   linkv1connect.LinkServiceClient

	mu       sync.Mutex
	legs     int
	events   []sprintFiveTapEvent
	welcomes map[int]uint64
}

type sprintFiveTapEvent struct {
	leg   int
	event *linkv1.Event
}

type sprintFiveWirePiece struct {
	leg      int
	number   uint64
	turn     uint64
	itemID   string
	position uint32
	text     string
}

func startSprintFiveOutputTap(t *testing.T, upstream linkv1connect.LinkServiceClient) *sprintFiveOutputTap {
	t.Helper()
	tap := &sprintFiveOutputTap{upstream: upstream, welcomes: make(map[int]uint64)}
	_, handler := linkv1connect.NewLinkServiceHandler(tap)
	server := httptest.NewUnstartedServer(handler)
	server.Config.Protocols = new(http.Protocols)
	server.Config.Protocols.SetUnencryptedHTTP2(true)
	server.Start()
	t.Cleanup(server.Close)
	transport := &http.Transport{Protocols: server.Config.Protocols}
	t.Cleanup(transport.CloseIdleConnections)
	tap.client = linkv1connect.NewLinkServiceClient(&http.Client{Transport: transport}, server.URL)
	return tap
}

func (p *sprintFiveOutputTap) Join(ctx context.Context, call *connect.Request[linkv1.JoinRequest]) (*connect.Response[linkv1.JoinResponse], error) {
	reply, err := p.upstream.Join(ctx, connect.NewRequest(call.Msg))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(reply.Msg), nil
}

// GetStartInstructions and CallTool pass the calls beside the stream through, with the
// connection token, so that a start of sprint 7 fetches its role instructions here too.
func (p *sprintFiveOutputTap) GetStartInstructions(ctx context.Context, call *connect.Request[linkv1.GetStartInstructionsRequest]) (*connect.Response[linkv1.GetStartInstructionsResponse], error) {
	forward := connect.NewRequest(call.Msg)
	forward.Header().Set(sprintSevenTokenHeader, call.Header().Get(sprintSevenTokenHeader))
	reply, err := p.upstream.GetStartInstructions(ctx, forward)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(reply.Msg), nil
}

func (p *sprintFiveOutputTap) CallTool(ctx context.Context, call *connect.Request[linkv1.CallToolRequest]) (*connect.Response[linkv1.CallToolResponse], error) {
	forward := connect.NewRequest(call.Msg)
	forward.Header().Set(sprintSevenTokenHeader, call.Header().Get(sprintSevenTokenHeader))
	reply, err := p.upstream.CallTool(ctx, forward)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(reply.Msg), nil
}

func (p *sprintFiveOutputTap) Open(ctx context.Context, downstream *connect.BidiStream[linkv1.OpenRequest, linkv1.OpenResponse]) error {
	p.mu.Lock()
	p.legs++
	leg := p.legs
	p.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	upstream := p.upstream.Open(ctx)
	defer upstream.CloseResponse()
	go func() {
		defer upstream.CloseRequest()
		for {
			frame, err := downstream.Receive()
			if err != nil {
				return
			}
			if event := frame.GetEvent(); event != nil {
				p.mu.Lock()
				p.events = append(p.events, sprintFiveTapEvent{leg, proto.Clone(event).(*linkv1.Event)})
				p.mu.Unlock()
			}
			if upstream.Send(frame) != nil {
				cancel()
				return
			}
		}
	}()
	for {
		reply, err := upstream.Receive()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			const refusal = "Lgtm-Link-Refusal"
			for _, reason := range upstream.ResponseTrailer().Values(refusal) {
				downstream.ResponseTrailer().Add(refusal, reason)
			}
			return connect.NewError(connect.CodeOf(err), errors.New("The tapped link ended."))
		}
		if welcome := reply.GetWelcome(); welcome != nil {
			p.mu.Lock()
			p.welcomes[leg] = welcome.GetLastEventNumber()
			p.mu.Unlock()
		}
		if downstream.Send(reply) != nil {
			return nil
		}
	}
}

func (p *sprintFiveOutputTap) observe() ([]sprintFiveTapEvent, map[int]uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	events := make([]sprintFiveTapEvent, len(p.events))
	for i, event := range p.events {
		events[i] = sprintFiveTapEvent{event.leg, proto.Clone(event.event).(*linkv1.Event)}
	}
	welcomes := make(map[int]uint64, len(p.welcomes))
	for leg, mark := range p.welcomes {
		welcomes[leg] = mark
	}
	return events, welcomes
}

// outputs returns each numbered text piece of an agent once, in order of first transmission.
func (p *sprintFiveOutputTap) outputs(agentID string) []sprintFiveWirePiece {
	events, _ := p.observe()
	seen := make(map[uint64]bool)
	var pieces []sprintFiveWirePiece
	for _, tapped := range events {
		output := tapped.event.GetThreadOutput()
		if output == nil || output.GetAgentId() != agentID || output.GetText() == nil || seen[tapped.event.GetNumber()] {
			continue
		}
		seen[tapped.event.GetNumber()] = true
		pieces = append(pieces, sprintFiveWirePiece{
			leg: tapped.leg, number: tapped.event.GetNumber(), turn: output.GetTurn(), itemID: output.GetItemId(),
			position: output.GetText().GetPosition(), text: output.GetText().GetText(),
		})
	}
	return pieces
}

// sources returns each tapped event and the joined text of all pieces, so a
// value cut across two pieces is found as well.
func (p *sprintFiveOutputTap) sources() []sprintFiveSource {
	events, _ := p.observe()
	var sources []sprintFiveSource
	var joined bytes.Buffer
	for _, tapped := range events {
		raw, err := proto.Marshal(tapped.event)
		if err == nil {
			sources = append(sources, sprintFiveSource{fmt.Sprintf("link event %d", tapped.event.GetNumber()), raw})
		}
		joined.WriteString(tapped.event.GetThreadOutput().GetText().GetText())
	}
	return append(sources, sprintFiveSource{"the joined text pieces on the link", joined.Bytes()})
}

func testSprintFiveOutputTapControl(t *testing.T) {
	peer := &relayControlPeer{arrived: make(chan *linkv1.OpenRequest, 16)}
	_, handler := linkv1connect.NewLinkServiceHandler(peer)
	upstream := httptest.NewUnstartedServer(handler)
	upstream.Config.Protocols = new(http.Protocols)
	upstream.Config.Protocols.SetUnencryptedHTTP2(true)
	upstream.Start()
	t.Cleanup(upstream.Close)
	transport := &http.Transport{Protocols: upstream.Config.Protocols}
	t.Cleanup(transport.CloseIdleConnections)
	tap := startSprintFiveOutputTap(t, linkv1connect.NewLinkServiceClient(&http.Client{Transport: transport}, upstream.URL))

	stream := openPairedStream(t, tap.client)
	hello := pairedHello(&linkv1.Hello{LinkRevision: 2, FirstEventNumber: 4})
	sendPairedFrame(t, stream, hello)
	if !proto.Equal(receive(t, peer.arrived, "the tapped Hello"), hello) {
		t.Fatal("The tap did not forward the exact Hello.")
	}
	const agentID, itemID = "10000000-0000-4000-8000-000000000004", "fixture-item"
	for i, text := range []string{"first piece ", "second \U0001F600 piece"} {
		number := uint64(4 + i)
		event := &linkv1.Event{Number: number, HappenedAt: timestamppb.New(time.Unix(1_800_000_000, 0)),
			Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
				AgentId: agentID, StartId: "fixture-start", RunId: "fixture-run", Turn: 1, ItemId: itemID,
				Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT,
				Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Position: uint32(i * len("first piece ")), Text: text}},
			}}}
		sendPairedFrame(t, stream, pairedEvent(event))
		if !proto.Equal(receive(t, peer.arrived, "the tapped event").GetEvent(), event) {
			t.Fatalf("The tap did not forward event %d unchanged.", number)
		}
		if receivePairedFrame(t, stream).GetEventAck().GetThrough() != number {
			t.Fatalf("The tap did not return the acknowledgement of event %d.", number)
		}
	}
	got := tap.outputs(agentID)
	want := []sprintFiveWirePiece{
		{leg: 1, number: 4, turn: 1, itemID: itemID, position: 0, text: "first piece "},
		{leg: 1, number: 5, turn: 1, itemID: itemID, position: uint32(len("first piece ")), text: "second \U0001F600 piece"},
	}
	if !slices.Equal(got, want) {
		t.Fatal("The tap did not record each piece with its number, item, position and exact text.")
	}
	sources := tap.sources()
	if len(sources) != 3 || len(tap.outputs("another agent")) != 0 {
		t.Fatal("The tap recorded events of another agent or lost an encoded frame.")
	}
	if string(sources[2].data) != "first piece second \U0001F600 piece" {
		t.Fatal("The tap did not join the text pieces in wire order.")
	}
}

// sprintFiveBuffered is one event of the runner's durable buffer, read from a copy.
type sprintFiveBuffered struct {
	number uint64
	size   int
	event  *linkv1.Event
}

// readSprintFiveBuffer copies runner.db so that it does not take the live
// runner's database lock, then reads the numbered events bucket.
func readSprintFiveBuffer(t *testing.T, stateDir string) ([]sprintFiveBuffered, []byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(stateDir, "runner.db"))
	copyPath := filepath.Join(t.TempDir(), "runner.db")
	if err != nil || os.WriteFile(copyPath, data, 0o600) != nil {
		t.Fatal("Could not copy the fixture's runner database for inspection.")
	}
	defer os.Remove(copyPath)
	db, err := bolt.Open(copyPath, 0o600, &bolt.Options{ReadOnly: true, Timeout: time.Second})
	if err != nil {
		t.Fatal("Could not open the copied runner database.")
	}
	defer db.Close()
	var buffered []sprintFiveBuffered
	if db.View(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte("events"))
		if bucket == nil {
			return errors.New("the events bucket is missing")
		}
		return bucket.ForEach(func(key, body []byte) error {
			event := new(linkv1.Event)
			if len(key) != 8 || len(body) < 2 || body[0] != 1 || proto.Unmarshal(body[1:], event) != nil {
				return errors.New("the stored report is invalid")
			}
			buffered = append(buffered, sprintFiveBuffered{binary.BigEndian.Uint64(key), len(body), event})
			return nil
		})
	}) != nil {
		t.Fatal("Could not read the copied runner buffer.")
	}
	return buffered, data
}

// waitSprintFiveBufferBound polls a copy of runner.db until the durable buffer holds more than
// the configured bound less one event allowance, which is the bound in the sense of the design:
// the next piece does not fit. A copy taken while the live runner writes can be torn, so a poll
// that cannot read its copy tries again. It returns the occupancy it observed.
func waitSprintFiveBufferBound(t *testing.T, stateDir string) int {
	t.Helper()
	occupancy := 0
	waitFor(t, 30*time.Second, "the durable buffer at its configured bound", func() bool {
		buffered, ok := trySprintFiveBuffer(t, stateDir)
		if !ok {
			return false
		}
		occupancy = sprintFiveBufferOccupancy(buffered)
		return occupancy > sprintFiveOutputSmallBuffer-sprintFiveOutputEventAllowance
	})
	return occupancy
}

// trySprintFiveBuffer is readSprintFiveBuffer for a poll: a copy that cannot be read reports false.
func trySprintFiveBuffer(t *testing.T, stateDir string) (buffered []sprintFiveBuffered, ok bool) {
	t.Helper()
	// A torn copy can make the database library panic on a page it cannot read.
	defer func() {
		if recover() != nil {
			buffered, ok = nil, false
		}
	}()
	data, err := os.ReadFile(filepath.Join(stateDir, "runner.db"))
	if err != nil {
		return nil, false
	}
	copyPath := filepath.Join(t.TempDir(), "runner.db")
	if os.WriteFile(copyPath, data, 0o600) != nil {
		return nil, false
	}
	defer os.Remove(copyPath)
	db, err := bolt.Open(copyPath, 0o600, &bolt.Options{ReadOnly: true, Timeout: time.Second})
	if err != nil {
		return nil, false
	}
	defer db.Close()
	if db.View(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte("events"))
		if bucket == nil {
			return errors.New("the events bucket is missing")
		}
		return bucket.ForEach(func(key, body []byte) error {
			event := new(linkv1.Event)
			if len(key) != 8 || len(body) < 2 || body[0] != 1 || proto.Unmarshal(body[1:], event) != nil {
				return errors.New("the stored report is invalid")
			}
			buffered = append(buffered, sprintFiveBuffered{binary.BigEndian.Uint64(key), len(body), event})
			return nil
		})
	}) != nil {
		return nil, false
	}
	return buffered, true
}

func sprintFiveBufferOccupancy(buffered []sprintFiveBuffered) int {
	total := 0
	for _, event := range buffered {
		total += event.size
	}
	return total
}

func testSprintFiveOutputBufferControl(t *testing.T) {
	state := t.TempDir()
	db, err := bolt.Open(filepath.Join(state, "runner.db"), 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		t.Fatal("Could not create the control runner database.")
	}
	defer db.Close()
	texts := []string{"buffered first ", "buffered second"}
	var want int
	if db.Update(func(tx *bolt.Tx) error {
		bucket, err := tx.CreateBucket([]byte("events"))
		if err != nil {
			return err
		}
		for i, text := range texts {
			body, err := proto.Marshal(&linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
				AgentId: "fixture-agent", Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: text}},
			}}})
			if err != nil {
				return err
			}
			var key [8]byte
			binary.BigEndian.PutUint64(key[:], uint64(7+i))
			body = append([]byte{1}, body...)
			want += len(body)
			if err := bucket.Put(key[:], body); err != nil {
				return err
			}
		}
		return nil
	}) != nil {
		t.Fatal("Could not write the control buffer.")
	}
	// The writer keeps its lock while the copy is read.
	buffered, raw := readSprintFiveBuffer(t, state)
	if len(buffered) != 2 || buffered[0].number != 7 || buffered[1].number != 8 ||
		buffered[0].event.GetThreadOutput().GetText().GetText() != texts[0] ||
		buffered[1].event.GetThreadOutput().GetText().GetText() != texts[1] {
		t.Fatal("The buffer reader lost an event number or its text.")
	}
	if sprintFiveBufferOccupancy(buffered) != want || !bytes.Contains(raw, []byte(texts[1])) {
		t.Fatal("The buffer reader did not measure the stored bodies.")
	}
}

// Planted values and the records searched for them. A finding names the
// value's label and the record, never the value.
type sprintFivePlanted struct{ label, value string }

type sprintFiveSource struct {
	name string
	data []byte
}

func sprintFivePlantedForms(value string) []string {
	raw := []byte(value)
	return []string{
		value, hex.EncodeToString(raw),
		base64.StdEncoding.EncodeToString(raw), base64.RawStdEncoding.EncodeToString(raw),
		base64.URLEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(raw),
	}
}

func sprintFiveFindPlanted(planted []sprintFivePlanted, sources []sprintFiveSource) []string {
	var found []string
	for _, value := range planted {
		for _, source := range sources {
			for _, form := range sprintFivePlantedForms(value.value) {
				if bytes.Contains(source.data, []byte(form)) {
					found = append(found, value.label+" in "+source.name)
					break
				}
			}
		}
	}
	return found
}

func requireSprintFiveNothingPlanted(t *testing.T, planted []sprintFivePlanted, sources []sprintFiveSource) {
	t.Helper()
	if len(sources) == 0 {
		t.Fatal("The planted-value search had no records to read.")
	}
	if found := sprintFiveFindPlanted(planted, sources); len(found) != 0 {
		t.Fatalf("A planted value left the machine: %s.", strings.Join(found, "; "))
	}
}

func testSprintFiveOutputPlantedControl(t *testing.T) {
	planted := []sprintFivePlanted{
		{"the first sign-in value", sprintFiveOutputFirstSignIn[0]},
		{"the second sign-in value", sprintFiveOutputFirstSignIn[1]},
	}
	value := []byte(sprintFiveOutputFirstSignIn[1])
	sources := []sprintFiveSource{
		{"a clean record", []byte("visible control text")},
		{"a raw record", []byte("before " + sprintFiveOutputFirstSignIn[0] + " after")},
		{"a hexadecimal column", []byte(`{"facts":"\\x00` + hex.EncodeToString(value) + `00"}`)},
		{"an encoded log", []byte(base64.RawURLEncoding.EncodeToString(value))},
	}
	got := sprintFiveFindPlanted(planted, sources)
	want := []string{
		"the first sign-in value in a raw record",
		"the second sign-in value in a hexadecimal column",
		"the second sign-in value in an encoded log",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("The planted-value search found %v, want %v.", got, want)
	}
	for _, finding := range got {
		if strings.Contains(finding, sprintFiveOutputFirstSignIn[0]) || strings.Contains(finding, sprintFiveOutputFirstSignIn[1]) {
			t.Fatal("A finding repeated the planted value.")
		}
	}
	if len(sprintFiveFindPlanted(planted, sources[:1])) != 0 {
		t.Fatal("The planted-value search reported a clean record.")
	}
	// A value cut over two pieces is found only in their joined text.
	half := len(sprintFiveOutputFirstSignIn[0]) / 2
	pieces := []sprintFiveSource{
		{"the first piece", []byte("head " + sprintFiveOutputFirstSignIn[0][:half])},
		{"the second piece", []byte(sprintFiveOutputFirstSignIn[0][half:] + " tail")},
	}
	if len(sprintFiveFindPlanted(planted, pieces)) != 0 {
		t.Fatal("The planted-value search found a value in only one half.")
	}
	joined := sprintFiveSource{"the joined pieces", append(slices.Clone(pieces[0].data), pieces[1].data...)}
	if got := sprintFiveFindPlanted(planted, []sprintFiveSource{joined}); !slices.Equal(got, []string{"the first sign-in value in the joined pieces"}) {
		t.Fatal("The planted-value search missed a value cut over two pieces.")
	}
}

// testSprintFiveOutputFilterScript proves that the raw agent output really
// carries every planted value, so the paired absence checks are not vacuous.
func testSprintFiveOutputFilterScript(t *testing.T) {
	agent := buildSprintFiveOutputAgent(t)
	const token = "fixture-connection-token-2d9f61a7c3"
	t.Run("Display", func(t *testing.T) {
		// Serial. The cases share the parent fixture (agent).
		marks, checkout := t.TempDir(), t.TempDir()
		refresh := sprintFiveOutputFirstSignIn[1]
		d := startSprintFiveDirect(t, agent, sprintFiveOutputDisplayScenario(t, marks, checkout, token, refresh).encode(t), marks, checkout)
		goal := d.handshake(checkout, "paired filter goal")
		requireSprintFiveOutputChild(t, marks, d.done)
		head := d.chunk()
		half := len(token) / 2
		if head != sprintFiveOutputVisibleHead()+token[:half] || strings.Contains(head, token) {
			t.Fatal("The first write did not end with only the head of the token.")
		}
		waitForSprintFiveMarker(t, marks, "token-head-written", d.done)
		d.release("release-token-tail")
		if tail := d.chunk(); tail != token[half:]+sprintFiveOutputSafeTail || head[len(head)-half:]+tail[:len(token)-half] != token {
			t.Fatal("The second write did not continue the split token.")
		}
		frame := d.next()
		if frame.Params.Update.Kind != "tool_call" || frame.Params.Update.ToolID != "fixture-tool" ||
			frame.Params.Update.Title != sprintFiveOutputToolHead+refresh+sprintFiveOutputToolTail {
			t.Fatal("The tool call did not carry the planted value in its title.")
		}
		d.endTurn(goal, "turn-finished")
		d.finish()
	})
	t.Run("Rotation", func(t *testing.T) {
		// Serial. The cases share the parent fixture (agent).
		marks, checkout := t.TempDir(), t.TempDir()
		d := startSprintFiveDirect(t, agent, sprintFiveOutputRotationScenario(t, marks, checkout, token).encode(t), marks, checkout)
		goal := d.handshake(checkout, "paired rotation goal")
		requireSprintFiveOutputChild(t, marks, d.done)
		if !strings.Contains(d.chunk(), "first-agent "+sprintFiveOutputFirstSignIn[0]) {
			t.Fatal("The first agent text did not carry the first sign-in value.")
		}
		waitForSprintFiveMarker(t, marks, "first-written", d.done)
		requireSprintFiveBarrier(t, nil, marks, "turn-finished")
		d.release("release-rotated")
		suffix := d.chunk()
		for _, value := range []string{sprintFiveOutputSecondSignIn[0], sprintFiveOutputSecondSignIn[1], sprintFiveOutputFirstSignIn[1], token} {
			if !strings.Contains(suffix, value) {
				t.Fatal("The held suffix did not carry every rotated and retained value.")
			}
		}
		d.endTurn(goal, "turn-finished")
		d.finish()
	})
	t.Run("Describe", func(t *testing.T) {
		// Serial. The cases share the parent fixture (agent).
		marks := t.TempDir()
		label := sprintFiveOutputSafeLabel + " " + sprintFiveOutputFirstSignIn[0]
		d := startSprintFiveDirect(t, agent, sprintFiveOutputDescribe(t, marks, label), marks, t.TempDir())
		d.reply(d.send("initialize", "", map[string]int{"protocolVersion": 1}))
		opened := d.reply(d.send("session/new", "described", map[string]any{"cwd": "/", "mcpServers": []string{}}))
		var session struct {
			ConfigOptions []struct {
				ID      string `json:"id"`
				Options []struct {
					Value string `json:"value"`
					Name  string `json:"name"`
				} `json:"options"`
			} `json:"configOptions"`
		}
		if json.Unmarshal(opened.Result, &session) != nil || len(session.ConfigOptions) != 3 ||
			session.ConfigOptions[1].ID != "model" || len(session.ConfigOptions[1].Options) != 1 ||
			session.ConfigOptions[1].Options[0].Name != label {
			t.Fatal("The description did not offer one model whose label carries the planted value.")
		}
		d.finish()
	})
}

// The paired fixture of item 4. Item 2's newSprintFiveFixture is not built yet,
// so this file assembles the same parts: the real server, the relay, a tap of
// the server's side of the link, the real runner and the scripted agent.

// sprintFiveOutputRunnerFixture mirrors the fields of runnertest.RunnerFixture that
// the plan fixes. attachSprintFiveOutputRunner copies it by field name.
type sprintFiveOutputRunnerFixture struct {
	HelperExecutable string
	AdapterPath      string
	AdapterSHA256    [32]byte
	ScriptDirectory  string
	SignInPath       string
	BufferBytes      int
	Checkpoint       func(context.Context, string, string, string, uint64) error
}

// attachSprintFiveOutputRunner sets runnertest.Options.Runner when Runner item 9 has
// published it, and reports false while the field is absent.
func attachSprintFiveOutputRunner(t *testing.T, opts *runnertest.Options, fixture sprintFiveOutputRunnerFixture) bool {
	t.Helper()
	field := reflect.ValueOf(opts).Elem().FieldByName("Runner")
	if !field.IsValid() {
		return false
	}
	if field.Kind() != reflect.Pointer || field.Type().Elem().Kind() != reflect.Struct {
		t.Fatal("runnertest.Options.Runner is not a pointer to the fixture the plan fixes.")
	}
	value := reflect.New(field.Type().Elem())
	source := reflect.ValueOf(fixture)
	for i := range source.NumField() {
		name := source.Type().Field(i).Name
		target := value.Elem().FieldByName(name)
		if !target.IsValid() || !target.CanSet() || target.Type() != source.Field(i).Type() {
			t.Fatalf("runnertest.RunnerFixture lacks the field %s with the type the plan fixes.", name)
		}
		target.Set(source.Field(i))
	}
	field.Set(value)
	return true
}

type sprintFiveCheckpoint struct {
	name, agentID, id string
	number            uint64
}

type sprintFiveCheckpoints struct {
	mu   sync.Mutex
	seen []sprintFiveCheckpoint
}

func (c *sprintFiveCheckpoints) record(_ context.Context, name, agentID, id string, number uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seen = append(c.seen, sprintFiveCheckpoint{name, agentID, id, number})
	return nil
}

func (c *sprintFiveCheckpoints) find(name, agentID string) (sprintFiveCheckpoint, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, seen := range slices.Backward(c.seen) {
		if seen.name == name && seen.agentID == agentID {
			return seen, true
		}
	}
	return sprintFiveCheckpoint{}, false
}

// accepted returns the largest cumulative accepted byte count of an agent.
func (c *sprintFiveCheckpoints) accepted(agentID string) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	var most uint64
	for _, seen := range c.seen {
		if seen.name == sprintFiveOutputAccepted && seen.agentID == agentID {
			most = max(most, seen.number)
		}
	}
	return most
}

// sprintFiveAckGate holds one acknowledgement after its event committed.
type sprintFiveAckGate struct {
	mu       sync.Mutex
	machine  string
	selected func(uint64) bool
	used     bool
	entered  chan uint64
	release  chan struct{}
}

func (g *sprintFiveAckGate) hook(ctx context.Context, machine string, mark uint64) {
	g.mu.Lock()
	selected := g.selected != nil && !g.used && machine == g.machine && g.selected(mark)
	if selected {
		g.used = true
	}
	g.mu.Unlock()
	if !selected {
		return
	}
	g.entered <- mark
	select {
	case <-g.release:
	case <-ctx.Done():
	}
}

type sprintFiveOutputCapture struct {
	diagnostics
	rawMu sync.Mutex
	raw   bytes.Buffer
}

func (c *sprintFiveOutputCapture) Write(p []byte) (int, error) {
	c.rawMu.Lock()
	c.raw.Write(p)
	c.rawMu.Unlock()
	return c.diagnostics.Write(p)
}

func (c *sprintFiveOutputCapture) bytes() []byte {
	c.rawMu.Lock()
	defer c.rawMu.Unlock()
	return bytes.Clone(c.raw.Bytes())
}

type sprintFiveOutputOptions struct {
	bufferBytes int
	modelLabel  string
	ackGate     bool
}

type sprintFiveOutputFixture struct {
	modelsOnce  sync.Once
	server      *servertest.Server
	page        lgtmv1connect.RunnerServiceClient
	projects    lgtmv1connect.ProjectServiceClient
	agents      lgtmv1connect.AgentServiceClient
	relay       *relay
	tap         *sprintFiveOutputTap
	opts        runnertest.Options
	db          *pgx.Conn
	id          string
	home        string
	scripts     string
	marks       string
	signIn      string
	runner      bool
	runnerLog   *sprintFiveOutputCapture
	serverLog   *sprintFiveOutputCapture
	acks        *sprintFiveAckGate
	checkpoints *sprintFiveCheckpoints
	run         *runningRunner
	leg         *relayLeg

	holdArmed   atomic.Bool
	holdOnce    atomic.Bool
	holdEngaged chan struct{}
	holdRelease chan struct{}

	mu       sync.Mutex
	tokens   []string
	scenario func(startID string) []byte
	starts   []string
	writeErr bool
	watched  [][]byte
}

func newSprintFiveOutputFixture(t *testing.T, options sprintFiveOutputOptions) *sprintFiveOutputFixture {
	t.Helper()
	requirePostgres(t)
	f := &sprintFiveOutputFixture{
		runnerLog: new(sprintFiveOutputCapture), serverLog: new(sprintFiveOutputCapture),
		acks:        &sprintFiveAckGate{entered: make(chan uint64, 1), release: make(chan struct{})},
		checkpoints: new(sprintFiveCheckpoints),
		holdEngaged: make(chan struct{}), holdRelease: make(chan struct{}),
	}
	// Captured raw fixture material is discarded on cleanup.
	t.Cleanup(func() {
		f.runnerLog.rawMu.Lock()
		f.runnerLog.raw.Reset()
		f.runnerLog.rawMu.Unlock()
		f.serverLog.rawMu.Lock()
		f.serverLog.raw.Reset()
		f.serverLog.rawMu.Unlock()
	})
	seams := servertest.LinkSeams{}
	if options.ackGate {
		seams.BeforeEventAck = f.acks.hook
	}
	f.server = startPairedServer(t, servertest.Options{Password: fixturePassword, Log: f.serverLog, LinkSeams: seams})
	f.page = f.server.Clients(t)
	f.projects = projectService(f.server)
	f.agents = lgtmv1connect.NewAgentServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	f.tap = startSprintFiveOutputTap(t, f.server.Link())
	f.relay = startRelayWithControls(t, f.tap.client, relayControls{
		beforeReply: f.beforeReply,
		holdEvent:   f.holdEvent,
	})

	f.opts = newClient(t, nil)
	f.opts.Stderr = f.runnerLog
	f.home = f.opts.Getenv("HOME")
	installVersionProbe(t, &f.opts)
	f.scripts, f.marks = t.TempDir(), t.TempDir()
	f.signIn = filepath.Join(f.home, ".claude", ".credentials.json")
	f.writeSignIn(t, sprintFiveOutputFirstSignIn)
	label := options.modelLabel
	if label == "" {
		label = sprintFiveOutputSafeLabel
	}
	if os.WriteFile(filepath.Join(f.scripts, "describe.json"), sprintFiveOutputDescribe(t, f.marks, label), 0o600) != nil {
		t.Fatal("Could not write the description scenario.")
	}

	if reflect.ValueOf(f.opts).FieldByName("Runner").IsValid() {
		agent := buildSprintFiveOutputAgent(t)
		data, err := os.ReadFile(agent)
		if err != nil {
			t.Fatal("Could not read the scripted agent for its digest.")
		}
		f.runner = attachSprintFiveOutputRunner(t, &f.opts, sprintFiveOutputRunnerFixture{
			HelperExecutable: buildSprintFiveOutputHelper(t),
			AdapterPath:      agent,
			AdapterSHA256:    sha256.Sum256(data),
			ScriptDirectory:  f.scripts,
			SignInPath:       f.signIn,
			BufferBytes:      options.bufferBytes,
			Checkpoint:       f.checkpoints.record,
		})
	}

	token := issueToken(t, f.page, f.relay.address)
	ctx, cancel := fixtureContext(t, 20*time.Second)
	defer cancel()
	if runnertest.Join(ctx, f.opts, f.relay.address, token) != nil {
		t.Fatalf("The real runner did not complete enrollment (%s).", f.runnerLog.joinFailureCode())
	}
	f.id = readIdentity(t, f.opts).MachineID
	f.acks.mu.Lock()
	f.acks.machine = f.id
	f.acks.mu.Unlock()
	approve(t, f.page, f.id, "Output fixture")
	f.db = openObserver(t, f.server)
	// Registered before the runner, so it runs after the runner has stopped.
	t.Cleanup(func() { f.cleanupGroups(t) })
	f.run = startRunner(t, f.opts)
	f.leg = receive(t, f.relay.legs, "the approved output stream")
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	return f
}

func buildSprintFiveOutputHelper(t *testing.T) string {
	t.Helper()
	helper := filepath.Join(t.TempDir(), "lgtm-runner")
	ctx, cancel := fixtureContext(t, 3*time.Minute)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", helper, "../../../runner/cmd/lgtm-runner")
	build.Env = append(os.Environ(), "GOPROXY=off")
	if build.Run() != nil {
		t.Fatal("Could not build the runner helper.")
	}
	return helper
}

func (f *sprintFiveOutputFixture) writeSignIn(t *testing.T, values [2]string) {
	t.Helper()
	body, err := json.Marshal(map[string]map[string]string{"claudeAiOauth": {"accessToken": values[0], "refreshToken": values[1]}})
	if err != nil || os.MkdirAll(filepath.Dir(f.signIn), 0o700) != nil ||
		os.WriteFile(f.signIn+".next", body, 0o600) != nil || os.Rename(f.signIn+".next", f.signIn) != nil {
		t.Fatal("Could not write the fixture sign-in file.")
	}
}

func (f *sprintFiveOutputFixture) beforeReply(_ context.Context, frame *linkv1.OpenResponse) bool {
	if welcome := frame.GetWelcome(); welcome != nil {
		f.mu.Lock()
		f.tokens = append(f.tokens, welcome.GetConnectionToken())
		f.mu.Unlock()
	}
	command := frame.GetCommand()
	if command.GetStartAgent() == nil {
		return true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	path := filepath.Join(f.scripts, command.GetId()+".json")
	if f.scenario == nil || slices.Contains(f.starts, command.GetId()) {
		return true
	}
	f.starts = append(f.starts, command.GetId())
	script := sprintFiveOpeningPrompt(f.scenario(command.GetId()), command.GetStartAgent())
	if os.WriteFile(path, sprintFiveStartScript(script, command.GetStartAgent(), f.opts), 0o600) != nil {
		f.writeErr = true
		return false
	}
	return true
}

// sprintFiveOpeningPrompt returns a start's scenario whose first session/prompt expects the
// project lead's whole opening input, when the scenario expects that input's goal part. Since issue
// 1894 (2026-12-05), a new lead's first prompt is its goal and then the steps of its project's first
// phase in one input. The whole input is still compared byte for byte, and every later prompt and
// every other start are unchanged.
func sprintFiveOpeningPrompt(script []byte, start *linkv1.StartAgent) []byte {
	goal := openingGoal(start)
	if goal == start.GetGoal() {
		return script
	}
	var scenario map[string]json.RawMessage
	var steps []map[string]json.RawMessage
	if json.Unmarshal(script, &scenario) != nil || json.Unmarshal(scenario["steps"], &steps) != nil {
		return script
	}
	for _, step := range steps {
		var method string
		if json.Unmarshal(step["expect_method"], &method) != nil || method != "session/prompt" {
			continue
		}
		var params struct {
			SessionID string `json:"sessionId"`
			Prompt    []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"prompt"`
		}
		if json.Unmarshal(step["expect_params"], &params) != nil || len(params.Prompt) != 1 || params.Prompt[0].Text != goal {
			return script
		}
		params.Prompt[0].Text = start.GetGoal()
		expected, err := json.Marshal(params)
		if err != nil {
			return script
		}
		step["expect_params"] = expected
		break
	}
	encoded, err := json.Marshal(steps)
	if err != nil {
		return script
	}
	scenario["steps"] = encoded
	whole, err := json.Marshal(scenario)
	if err != nil {
		return script
	}
	return whole
}

func (f *sprintFiveOutputFixture) holdEvent(uint64) <-chan struct{} {
	if !f.holdArmed.Load() || f.holdOnce.Swap(true) {
		return nil
	}
	close(f.holdEngaged)
	return f.holdRelease
}

// latestToken returns the connection token of the newest Welcome that the relay passed.
func (f *sprintFiveOutputFixture) latestToken(t *testing.T) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.tokens) == 0 || f.tokens[len(f.tokens)-1] == "" {
		t.Fatal("The relay did not observe the connection token of the newest Welcome.")
	}
	return f.tokens[len(f.tokens)-1]
}

func (f *sprintFiveOutputFixture) cleanupGroups(t *testing.T) {
	_ = os.WriteFile(filepath.Join(f.marks, "finish"), nil, 0o600)
	path := filepath.Join(f.marks, "child.json")
	data, err := os.ReadFile(path)
	var group sprintFiveGroup
	if err != nil || json.Unmarshal(data, &group) != nil || group.PGID <= 1 || group.PGID == unix.Getpgrp() {
		return
	}
	// The guard ends the group after the runner stops. Allow it a bounded time.
	deadline := time.Now().Add(fixtureWait(t, 10*time.Second))
	for sprintFiveGroupAlive(group.PGID) && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if sprintFiveGroupAlive(group.PGID) {
		// The group was recorded by the fixture's own passive child.
		_ = unix.Kill(-group.PGID, unix.SIGKILL)
		t.Error("The fixture's agent group was still alive after the runner stopped.")
	}
}

// requireSprintFiveOutputBoundary stops a scenario with one marked skip until
// the parts it waits for are built.
func (f *sprintFiveOutputFixture) requireBoundary(t *testing.T) {
	t.Helper()
	if !f.runner {
		// Skip marked by the item 4 test writer.
		t.Skip("Waits for Runner item 9: runnertest.Options.Runner with the scripted adapter and the output checkpoints, in the joint revision 3 cutover.")
	}
	ctx, cancel := fixtureContext(t, 10*time.Second)
	defer cancel()
	watch, err := f.agents.WatchAgents(ctx, connect.NewRequest(&webv1.WatchAgentsRequest{}))
	if err == nil {
		defer watch.Close()
		if watch.Receive() {
			return
		}
		err = watch.Err()
	}
	if connect.CodeOf(err) == connect.CodeUnimplemented {
		// Skip marked by the item 4 test writer.
		t.Skip("Waits for Agents item 9: the Agent service and the project creation composed into the server, in the joint revision 3 cutover.")
	}
	t.Fatal("The Agent service did not answer the protected collection watch.")
}

func (f *sprintFiveOutputFixture) keep(msg proto.Message) {
	raw, err := proto.Marshal(msg)
	if err != nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.watched = append(f.watched, raw)
}

func (f *sprintFiveOutputFixture) waitChoice(t *testing.T) *webv1.HarnessChoice {
	t.Helper()
	f.modelsOnce.Do(func() { setupProjectAccounts(t, f.server, f.id, false) })
	var choice *webv1.HarnessChoice
	waitFor(t, 30*time.Second, "a usable description of the scripted harness", func() bool {
		ctx, cancel := fixtureContext(t, 5*time.Second)
		defer cancel()
		watch, err := f.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		if !watch.Receive() {
			return false
		}
		f.keep(watch.Msg())
		for _, row := range watch.Msg().GetAll().GetChoices() {
			if row.GetRunnerId() == f.id && row.GetHarness() == "claude" && row.GetDescription().GetSignedIn() {
				choice = row
				return true
			}
		}
		return false
	})
	return choice
}

func (f *sprintFiveOutputFixture) addCheckout(t *testing.T, root string) string {
	t.Helper()
	reply := requireAddReply(t, finishAdd(t, beginAdd(t, f.projects, f.id, newPairedID(), root)), f.id, root)
	return reply.GetRepository().GetId()
}

// createLead installs the start scenario, which the relay writes under the
// actual start identifier before the start reaches the runner.
func (f *sprintFiveOutputFixture) createLead(t *testing.T, repositoryID, goal string, scenario func(startID string) []byte) string {
	t.Helper()
	f.mu.Lock()
	f.scenario = scenario
	f.mu.Unlock()
	model, effort := accountUsageOpus, "high"
	permission := webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	req := connect.NewRequest(&webv1.CreateProjectRequest{
		RunnerId: f.id, RepositoryId: repositoryID, Goal: goal, Harness: "claude",
		ModelId: &model, EffortId: &effort, PermissionLevel: &permission,
	})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	reply, err := f.projects.CreateProject(t.Context(), req)
	if err != nil || reply.Msg.GetLeadAgentId() == "" {
		t.Fatal("The protected project creation did not return a lead.")
	}
	return reply.Msg.GetLeadAgentId()
}

func (f *sprintFiveOutputFixture) sendMessage(t *testing.T, agentID, text string) uint64 {
	t.Helper()
	req := connect.NewRequest(&webv1.SendMessageRequest{AgentId: agentID, Text: text})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	reply, err := f.agents.SendMessage(t.Context(), req)
	if err != nil {
		t.Fatalf("The protected message call failed (%s).", connect.CodeOf(err))
	}
	return reply.Msg.GetTurn()
}

func (f *sprintFiveOutputFixture) stopAgent(t *testing.T, agentID string) {
	t.Helper()
	req := connect.NewRequest(&webv1.StopAgentRequest{AgentId: agentID})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.agents.StopAgent(t.Context(), req); err != nil {
		t.Fatalf("The protected stop call failed (%s).", connect.CodeOf(err))
	}
}

// thread reads a fresh WatchThread window.
func (f *sprintFiveOutputFixture) thread(t *testing.T, agentID string) ([]*webv1.ThreadItem, bool) {
	t.Helper()
	ctx, cancel := fixtureContext(t, 5*time.Second)
	defer cancel()
	watch, err := f.agents.WatchThread(ctx, connect.NewRequest(&webv1.WatchThreadRequest{AgentId: agentID}))
	if err != nil {
		return nil, false
	}
	defer watch.Close()
	if !watch.Receive() || watch.Msg().GetAll() == nil {
		return nil, false
	}
	f.keep(watch.Msg())
	return watch.Msg().GetAll().GetItems(), true
}

func (f *sprintFiveOutputFixture) waitThread(t *testing.T, agentID, description string, ready func([]*webv1.ThreadItem) bool) []*webv1.ThreadItem {
	t.Helper()
	var items []*webv1.ThreadItem
	var ok bool
	// A failed watch and an incomplete thread look the same from outside, so a timeout says which it was. The texts
	// stay out of the log, because other tests plant secrets in them.
	defer func() {
		if t.Failed() {
			t.Logf("The last thread watch succeeded: %t, with %d items.", ok, len(items))
		}
	}()
	waitFor(t, 45*time.Second, description, func() bool {
		items, ok = f.thread(t, agentID)
		return ok && ready(items)
	})
	return items
}

func (f *sprintFiveOutputFixture) agent(t *testing.T, agentID string) *webv1.Agent {
	t.Helper()
	ctx, cancel := fixtureContext(t, 5*time.Second)
	defer cancel()
	watch, err := f.agents.WatchAgents(ctx, connect.NewRequest(&webv1.WatchAgentsRequest{}))
	if err != nil {
		return nil
	}
	defer watch.Close()
	if !watch.Receive() {
		return nil
	}
	f.keep(watch.Msg())
	for _, agent := range watch.Msg().GetAll().GetAgents() {
		if agent.GetId() == agentID {
			return agent
		}
	}
	return nil
}

func (f *sprintFiveOutputFixture) waitAgent(t *testing.T, agentID, description string, ready func(*webv1.Agent) bool) *webv1.Agent {
	t.Helper()
	var agent *webv1.Agent
	waitFor(t, 45*time.Second, description, func() bool {
		agent = f.agent(t, agentID)
		return agent != nil && ready(agent)
	})
	return agent
}

func sprintFiveIdle(agent *webv1.Agent) bool {
	return agent.GetState() == webv1.AgentState_AGENT_STATE_IDLE
}

func (f *sprintFiveOutputFixture) cut(t *testing.T) {
	t.Helper()
	f.relay.blockNew.Store(true)
	f.leg.cut()
	receive(t, f.leg.done, "the cut leg to close")
}

// restore opens the relay again and waits for the first leg that the server welcomes.
// A leg that the runner opened while the server was away ends without a Welcome.
func (f *sprintFiveOutputFixture) restore(t *testing.T, description string) {
	t.Helper()
	f.relay.blockNew.Store(false)
	deadline := time.Now().Add(fixtureWait(t, 45*time.Second))
	for time.Now().Before(deadline) {
		leg := receive(t, f.relay.legs, description)
		var ended bool
		waitFor(t, 30*time.Second, "the next leg's Welcome or end", func() bool {
			select {
			case <-leg.done:
				ended = true
			default:
			}
			return ended || leg.observe().welcomed
		})
		if leg.observe().welcomed {
			f.leg = leg
			return
		}
	}
	t.Fatalf("Timed out waiting for %s.", description)
}

func (f *sprintFiveOutputFixture) requireNoFixtureError(t *testing.T) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr {
		t.Fatal("The relay could not write the start scenario.")
	}
}

// records collects the records that the planted values must stay out of.
func (f *sprintFiveOutputFixture) records(t *testing.T) []sprintFiveSource {
	t.Helper()
	_, raw := readSprintFiveBuffer(t, f.opts.StateDir)
	sources := append(f.tap.sources(),
		sprintFiveSource{"the runner database and its event buffer", raw},
		sprintFiveSource{"the runner diagnostics", f.runnerLog.bytes()},
		sprintFiveSource{"the server diagnostics", f.serverLog.bytes()},
	)
	f.mu.Lock()
	for i, watched := range f.watched {
		sources = append(sources, sprintFiveSource{fmt.Sprintf("watch response %d", i+1), watched})
	}
	f.mu.Unlock()
	return append(sources, sprintFiveServerRecords(t, f.db)...)
}

// sprintFiveServerRecords reads the stored records that come from the machine.
// The owner's typed request, which the server stores with its operation and
// command, is not machine output and is left out.
func sprintFiveServerRecords(t *testing.T, db *pgx.Conn) []sprintFiveSource {
	t.Helper()
	var sources []sprintFiveSource
	for _, query := range []struct{ name, table, columns string }{
		{"the stored thread items", "thread_items", "*"},
		{"the stored output items", "thread_output_items", "*"},
		{"the stored agents", "agents", "*"},
		{"the stored harness choices", "harness_choices", "*"},
		{"the stored machine reports", "machines", "*"},
		{"the stored repositories", "repositories", "*"},
		{"the stored repository folders", "repository_folders", "*"},
		{"the stored folder outcomes", "folder_operations", "id, state, failure, reply"},
	} {
		if !scalar[bool](t, db, "SELECT to_regclass($1) IS NOT NULL", query.table) {
			continue
		}
		text := scalar[string](t, db, fmt.Sprintf(
			"SELECT coalesce(string_agg(row_to_json(x)::text, E'\\n'), '') FROM (SELECT %s FROM %s) x", query.columns, query.table))
		sources = append(sources, sprintFiveSource{query.name, []byte(text)})
	}
	return sources
}

func sprintFiveAgentItems(items []*webv1.ThreadItem, turn uint64) []*webv1.ThreadItem {
	var agentItems []*webv1.ThreadItem
	for _, item := range items {
		if item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT && (turn == 0 || item.GetTurn() == turn) {
			agentItems = append(agentItems, item)
		}
	}
	return agentItems
}

func sprintFiveJoinedText(items []*webv1.ThreadItem) string {
	var text strings.Builder
	for _, item := range items {
		text.WriteString(item.GetText())
	}
	return text.String()
}

// sprintFiveThreadTurns lists the turns of the agent items of a thread in item order.
func sprintFiveThreadTurns(items []*webv1.ThreadItem) []uint64 {
	var turns []uint64
	for _, item := range sprintFiveAgentItems(items, 0) {
		if !slices.Contains(turns, item.GetTurn()) {
			turns = append(turns, item.GetTurn())
		}
	}
	return turns
}

func sprintFiveTurns(pieces []sprintFiveWirePiece) []uint64 {
	var turns []uint64
	for _, piece := range pieces {
		if !slices.Contains(turns, piece.turn) {
			turns = append(turns, piece.turn)
		}
	}
	return turns
}

// requireSprintFiveWire checks the wire pieces of one answer against the
// expected split, and checks that items and positions are contiguous.
func requireSprintFiveWire(t *testing.T, pieces []sprintFiveWirePiece, text string, want []sprintFiveOutputPiece) {
	t.Helper()
	var joined strings.Builder
	item, itemID, length := -1, "", uint32(0)
	var got []sprintFiveOutputPiece
	seenItems := make(map[string]bool)
	for _, piece := range pieces {
		if !utf8.ValidString(piece.text) || piece.text == "" || len(piece.text) > sprintFiveOutputPieceBytes {
			t.Fatalf("Event %d carried an empty, oversized or cut character piece.", piece.number)
		}
		if piece.itemID != itemID {
			if seenItems[piece.itemID] {
				t.Fatalf("Event %d returned to an earlier item.", piece.number)
			}
			seenItems[piece.itemID] = true
			item, itemID, length = item+1, piece.itemID, 0
		}
		if piece.position != length || int(length)+len(piece.text) > sprintFiveOutputItemBytes {
			t.Fatalf("Event %d began at %d, want %d within one item.", piece.number, piece.position, length)
		}
		got = append(got, sprintFiveOutputPiece{item, piece.position, len(piece.text)})
		length += uint32(len(piece.text))
		joined.WriteString(piece.text)
	}
	if joined.String() != text {
		t.Fatal("The wire pieces did not carry the exact accepted bytes in order.")
	}
	if want != nil && !slices.Equal(got, want) {
		t.Fatalf("The wire pieces were %v, want %v.", got, want)
	}
}

func requireSprintFiveStoredItems(t *testing.T, items []*webv1.ThreadItem, want []string) {
	t.Helper()
	var got []string
	var last uint64
	for _, item := range items {
		if item.GetNumber() <= last || len(item.GetText()) > sprintFiveOutputItemBytes {
			t.Fatal("The stored agent items are out of order or exceed an item.")
		}
		last = item.GetNumber()
		got = append(got, item.GetText())
	}
	if !slices.Equal(got, want) {
		t.Fatal("The stored agent items did not hold the expected exact texts in order.")
	}
}

func sprintFiveItemTexts(text string, pieces []sprintFiveOutputPiece) []string {
	var items []string
	for _, piece := range pieces {
		if piece.item == len(items) {
			items = append(items, "")
		}
		items[piece.item] += text[:piece.length]
		text = text[piece.length:]
	}
	return items
}

// requireSprintFiveNoRetiredReplay checks that a leg sends nothing that its Welcome retired.
func requireSprintFiveNoRetiredReplay(t *testing.T, tap *sprintFiveOutputTap) {
	t.Helper()
	events, welcomes := tap.observe()
	for _, tapped := range events {
		if mark, ok := welcomes[tapped.leg]; ok && tapped.leg > 1 && tapped.event.GetNumber() <= mark {
			t.Fatalf("Leg %d sent event %d after its Welcome retired it.", tapped.leg, tapped.event.GetNumber())
		}
	}
}

func installSprintFiveOutputAudit(t *testing.T, db *pgx.Conn) {
	t.Helper()
	execute(t, db, `
CREATE TABLE linktest_output_audit (ordinal bigserial PRIMARY KEY, agent_id text NOT NULL, number bigint NOT NULL, length integer NOT NULL);
CREATE FUNCTION linktest_output_audit_write() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.kind = 'agent' AND (TG_OP = 'INSERT' OR NEW.text IS DISTINCT FROM OLD.text) THEN
        INSERT INTO linktest_output_audit (agent_id, number, length) VALUES (NEW.agent_id, NEW.number, octet_length(NEW.text));
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER linktest_output_audit_trigger AFTER INSERT OR UPDATE ON thread_items
FOR EACH ROW EXECUTE FUNCTION linktest_output_audit_write();
`)
}

type sprintFiveAuditWrite struct {
	number uint64
	length int
}

func readSprintFiveOutputAudit(t *testing.T, db *pgx.Conn, agentID string) []sprintFiveAuditWrite {
	t.Helper()
	numbers := scalar[[]int64](t, db, "SELECT coalesce(array_agg(number ORDER BY ordinal), '{}') FROM linktest_output_audit WHERE agent_id=$1", agentID)
	lengths := scalar[[]int32](t, db, "SELECT coalesce(array_agg(length ORDER BY ordinal), '{}') FROM linktest_output_audit WHERE agent_id=$1", agentID)
	writes := make([]sprintFiveAuditWrite, len(numbers))
	for i := range numbers {
		writes[i] = sprintFiveAuditWrite{uint64(numbers[i]), int(lengths[i])}
	}
	return writes
}

func testSprintFiveOutputAppliedAckLost(t *testing.T) {
	f := newSprintFiveOutputFixture(t, sprintFiveOutputOptions{bufferBytes: sprintFiveOutputLargeBuffer, ackGate: true})
	f.requireBoundary(t)
	installSprintFiveOutputAudit(t, f.db)
	f.waitChoice(t)
	root, _, _ := gitCheckout(t)
	repository := f.addCheckout(t, root)
	marks := f.marks
	scenario := func(string) []byte { return sprintFiveOutputAckScenario(t, marks, root).encode(t) }
	first, second := sprintFiveOutputAckFirst, "and the answer after it"

	var agentID atomic.Value
	agentID.Store("")
	f.acks.mu.Lock()
	f.acks.selected = func(mark uint64) bool {
		lead, _ := agentID.Load().(string)
		return slices.ContainsFunc(f.tap.outputs(lead), func(piece sprintFiveWirePiece) bool { return piece.number == mark })
	}
	f.acks.mu.Unlock()
	lead := f.createLead(t, repository, "paired output goal", scenario)
	agentID.Store(lead)
	waitForSprintFiveMarker(t, marks, "first-written", nil)
	number := receive(t, f.acks.entered, "the committed output to reach its acknowledgement gate")
	f.requireNoFixtureError(t)

	// The tap counts a piece before it is sent, so a failure also reports what the server stored.
	defer func() {
		if !t.Failed() {
			return
		}
		for _, piece := range f.tap.outputs(lead) {
			t.Logf("Output piece %d on connection %d at position %d has %d bytes.", piece.number, piece.leg, piece.position, len(piece.text))
		}
		t.Logf("The server's mark is %d, its audit is %+v, and it stored %d bytes of the answer.", mark(t, f.db, f.id), readSprintFiveOutputAudit(t, f.db, lead),
			scalar[int64](t, f.db, "SELECT coalesce(sum(octet_length(text)),0)::bigint FROM thread_items WHERE agent_id=$1 AND kind='agent'", lead))
		t.Logf("The agent is %s.", scalar[string](t, f.db, "SELECT state || ' ' || coalesce(failure_reason,'') FROM agents WHERE id=$1", lead))
	}()

	// The output write committed before the gate, and its acknowledgement never left.
	if got := mark(t, f.db, f.id); got != number {
		t.Fatalf("The server's mark was %d at the gate, want the committed output %d.", got, number)
	}
	if text := scalar[string](t, f.db, "SELECT coalesce(string_agg(text, '' ORDER BY number), '') FROM thread_items WHERE agent_id=$1 AND kind='agent'", lead); text != first {
		t.Fatal("The gated output was not committed before its acknowledgement.")
	}
	if slices.Contains(f.leg.observe().acks, number) {
		t.Fatal("The gated acknowledgement reached the runner.")
	}

	// Restart the server with the same database and vault. The runner and the agent stay alive.
	f.server.Restart(t)
	f.restore(t, "the stream after the server restart")
	trace := f.leg.observe()
	if trace.acknowledgedEventNumber >= number || trace.hello.first > number || trace.lastEventNumber < number {
		t.Fatal("The Hello after the restart did not still cover the retained output.")
	}
	if trace.mark != number {
		t.Fatalf("The Welcome acknowledged %d, want the committed output %d.", trace.mark, number)
	}
	items := f.waitThread(t, lead, "the retained output in a fresh thread watch", func(items []*webv1.ThreadItem) bool {
		return sprintFiveJoinedText(sprintFiveAgentItems(items, 0)) == first
	})
	retained := sprintFiveAgentItems(items, 0)
	if len(retained) != 1 {
		t.Fatal("The retained output did not stay one item.")
	}

	if os.WriteFile(filepath.Join(marks, "release-second"), nil, 0o600) != nil {
		t.Fatal("Could not release the second answer piece.")
	}
	var shown string
	defer func() {
		if t.Failed() && shown != first+second {
			same := 0
			for same < min(len(shown), len(first+second)) && shown[same] == (first + second)[same] {
				same++
			}
			t.Logf("The thread showed %d bytes, want %d. The first difference is at byte %d.", len(shown), len(first+second), same)
		}
	}()
	items = f.waitThread(t, lead, "the whole answer after the restart", func(items []*webv1.ThreadItem) bool {
		shown = sprintFiveJoinedText(sprintFiveAgentItems(items, 0))
		return shown == first+second
	})
	f.waitAgent(t, lead, "the lead to be idle after its turn", sprintFiveIdle)
	answer := sprintFiveAgentItems(items, 0)
	if len(answer) != 1 || answer[0].GetNumber() != retained[0].GetNumber() || answer[0].GetText() != first+second {
		t.Fatal("The answer did not keep its item number and exact concatenated bytes.")
	}
	requireSprintFiveNoRetiredReplay(t, f.tap)
	requireSprintFiveWire(t, f.tap.outputs(lead), first+second, nil)

	// One application: the item reached the committed length once and then grew once.
	reached := 0
	for _, write := range readSprintFiveOutputAudit(t, f.db, lead) {
		if write.number != answer[0].GetNumber() || !slices.Contains([]int{0, len(first), len(first + second)}, write.length) {
			t.Fatal("The answer item was written with bytes other than its two accepted pieces.")
		}
		if write.length == len(first) {
			reached++
		}
	}
	if reached != 1 {
		t.Fatalf("The retained output was applied %d times, want once.", reached)
	}
}

func testSprintFiveOutputPieceAndItemBoundary(t *testing.T) {
	f := newSprintFiveOutputFixture(t, sprintFiveOutputOptions{bufferBytes: sprintFiveOutputLargeBuffer})
	f.requireBoundary(t)
	f.waitChoice(t)
	root, _, _ := gitCheckout(t)
	repository := f.addCheckout(t, root)
	marks := f.marks
	lead := f.createLead(t, repository, "paired boundary goal", func(string) []byte {
		return sprintFiveOutputBoundaryScenario(t, marks, root).encode(t)
	})

	waitForSprintFiveMarker(t, marks, "first-finished", nil)
	f.waitAgent(t, lead, "the first boundary turn to end", sprintFiveIdle)
	f.sendMessage(t, lead, "paired boundary second")
	waitForSprintFiveMarker(t, marks, "second-finished", nil)
	f.waitAgent(t, lead, "the second boundary turn to end", sprintFiveIdle)
	f.sendMessage(t, lead, "paired boundary third")
	waitForSprintFiveMarker(t, marks, "timer-head-written", nil)
	// The runner's timer flushes the head before the tail is written.
	waitFor(t, 10*time.Second, "the timer flush of the head", func() bool {
		return slices.ContainsFunc(f.tap.outputs(lead), func(piece sprintFiveWirePiece) bool {
			return piece.text == sprintFiveOutputTimerHead
		})
	})
	if os.WriteFile(filepath.Join(marks, "release-timer-tail"), nil, 0o600) != nil {
		t.Fatal("Could not release the timer tail.")
	}
	waitForSprintFiveMarker(t, marks, "third-finished", nil)
	f.waitAgent(t, lead, "the timer turn to end", sprintFiveIdle)
	f.requireNoFixtureError(t)

	pieces := f.tap.outputs(lead)
	turns := sprintFiveTurns(pieces)
	if len(turns) != 3 || !slices.IsSorted(turns) {
		t.Fatal("The wire did not carry output for the three boundary turns in order.")
	}
	timer := sprintFiveOutputTimerHead + sprintFiveOutputTimerTail
	cases := []struct {
		text string
		want []sprintFiveOutputPiece
	}{
		{sprintFiveOutputCaseA(), []sprintFiveOutputPiece{{0, 0, 16_383}, {0, 16_383, 5}}},
		{sprintFiveOutputCaseB(), []sprintFiveOutputPiece{{0, 0, 16_384}, {0, 16_384, 16_383}, {1, 0, 5}}},
		{timer, []sprintFiveOutputPiece{{0, 0, len(sprintFiveOutputTimerHead)}, {0, uint32(len(sprintFiveOutputTimerHead)), len(sprintFiveOutputTimerTail)}}},
	}
	items := f.waitThread(t, lead, "the three boundary answers", func(items []*webv1.ThreadItem) bool {
		threadTurns := sprintFiveThreadTurns(items)
		return len(threadTurns) == 3 && sprintFiveJoinedText(sprintFiveAgentItems(items, threadTurns[2])) == timer
	})
	// The wire turn and the thread's turn item are compared by order, not by number.
	threadTurns := sprintFiveThreadTurns(items)
	for i, tc := range cases {
		turn := turns[i]
		var turnPieces []sprintFiveWirePiece
		for _, piece := range pieces {
			if piece.turn == turn {
				turnPieces = append(turnPieces, piece)
			}
		}
		requireSprintFiveWire(t, turnPieces, tc.text, tc.want)
		requireSprintFiveStoredItems(t, sprintFiveAgentItems(items, threadTurns[i]), sprintFiveItemTexts(tc.text, tc.want))
	}
	persisted := scalar[[]string](t, f.db, "SELECT coalesce(array_agg(text ORDER BY number), '{}') FROM thread_items WHERE agent_id=$1 AND kind='agent'", lead)
	var want []string
	for _, tc := range cases {
		want = append(want, sprintFiveItemTexts(tc.text, tc.want)...)
	}
	if !slices.Equal(persisted, want) {
		t.Fatal("The persisted agent items did not hold the expected texts in item order.")
	}
}

func testSprintFiveOutputPressure(t *testing.T, stop bool) {
	f := newSprintFiveOutputFixture(t, sprintFiveOutputOptions{bufferBytes: sprintFiveOutputSmallBuffer})
	f.requireBoundary(t)
	f.waitChoice(t)
	root, _, _ := gitCheckout(t)
	repository := f.addCheckout(t, root)
	marks := f.marks
	lead := f.createLead(t, repository, "paired pressure goal", func(string) []byte {
		return sprintFiveOutputPressureScenario(t, marks, root).encode(t)
	})
	waitForSprintFiveMarker(t, marks, "goal-read", nil)
	group := readSprintFiveGroup(t, filepath.Join(marks, "child.json"))
	f.waitAgent(t, lead, "the lead to work on its goal", func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_WORKING
	})
	prefix := strings.Join(sprintFiveOutputPrefix(), "")
	whole := prefix + strings.Join(sprintFiveOutputSuffix(), "")

	if stop {
		// Hold acknowledgements before the buffer fills. Commands and results still pass.
		f.holdArmed.Store(true)
	} else {
		f.cut(t)
	}
	if os.WriteFile(filepath.Join(marks, "release-output"), nil, 0o600) != nil {
		t.Fatal("Could not release the pressure output.")
	}
	waitFor(t, 30*time.Second, "the runner's parked reader", func() bool {
		_, parked := f.checkpoints.find(sprintFiveOutputBackoff, lead)
		return parked
	})
	if parked, _ := f.checkpoints.find(sprintFiveOutputBackoff, lead); parked.number != 0 {
		t.Fatal("The parked-reader signal carried a number.")
	}
	// The first park comes from the runner's credit in memory, before its first flush. The durable
	// buffer is a separate witness, so wait until it reaches its bound.
	occupancy := waitSprintFiveBufferBound(t, f.opts.StateDir)
	if occupancy > sprintFiveOutputSmallBuffer {
		t.Fatalf("The durable buffer held %d bytes, want the configured bound of %d.", occupancy, sprintFiveOutputSmallBuffer)
	}
	accepted := f.checkpoints.accepted(lead)
	if accepted == 0 || accepted >= uint64(len(prefix)) || !sprintFiveOutputMarkerAbsent(t, marks, "prefix-written") {
		t.Fatal("The runner did not pause its read with part of the prefix unread.")
	}

	if !stop {
		f.restore(t, "the stream after the cut")
		waitForSprintFiveMarker(t, marks, "prefix-written", nil)
		if os.WriteFile(filepath.Join(marks, "release-suffix"), nil, 0o600) != nil {
			t.Fatal("Could not release the suffix.")
		}
		items := f.waitThread(t, lead, "every byte after the drain", func(items []*webv1.ThreadItem) bool {
			return len(sprintFiveJoinedText(sprintFiveAgentItems(items, 0))) >= len(whole)
		})
		f.waitAgent(t, lead, "the lead to be idle after the drain", sprintFiveIdle)
		if got := sprintFiveJoinedText(sprintFiveAgentItems(items, 0)); got != whole {
			same := 0
			for same < min(len(got), len(whole)) && got[same] == whole[same] {
				same++
			}
			t.Fatalf("The thread did not hold every byte that the agent wrote, in order: it holds %d bytes in %d items, want %d, and differs from byte %d.",
				len(got), len(sprintFiveAgentItems(items, 0)), len(whole), same)
		}
		if got := f.checkpoints.accepted(lead); got != uint64(len(whole)) {
			t.Fatalf("The runner accepted %d bytes, want all %d.", got, len(whole))
		}
		requireSprintFiveWire(t, f.tap.outputs(lead), whole, nil)
		requireSprintFiveNoRetiredReplay(t, f.tap)
		return
	}

	receive(t, f.holdEngaged, "the acknowledgement hold to engage")
	if !sprintFiveGroupAlive(group.PGID) {
		t.Fatal("The agent group ended before the stop.")
	}
	f.stopAgent(t, lead)
	waitFor(t, 15*time.Second, "the stop to end the group while acknowledgements are held", func() bool {
		return !sprintFiveGroupAlive(group.PGID)
	})
	if agent := f.agent(t, lead); agent == nil || !agent.GetHoldsFolder() || agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED {
		t.Fatal("The lead released its folder or stopped before its confirmation applied.")
	}
	close(f.holdRelease)
	stopped := f.waitAgent(t, lead, "the lead to stop and release its folder", func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED && !agent.GetHoldsFolder()
	})
	if stopped.GetStopping() {
		t.Fatal("The stopped lead still showed a pending stop.")
	}
	final := f.checkpoints.accepted(lead)
	if final < accepted || final >= uint64(len(prefix)) {
		t.Fatalf("The runner accepted %d bytes after the stop, want the read prefix of at least %d.", final, accepted)
	}
	items := f.waitThread(t, lead, "the accepted prefix and the stop note", func(items []*webv1.ThreadItem) bool {
		return len(items) > 0 && items[len(items)-1].GetNote().GetKind() == webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED_DURING_TURN
	})
	if sprintFiveJoinedText(sprintFiveAgentItems(items, 0)) != whole[:final] {
		t.Fatal("The thread did not hold the accepted prefix exactly once before the stop note.")
	}
	requireSprintFiveWire(t, f.tap.outputs(lead), whole[:final], nil)
	events, _ := f.tap.observe()
	lastOutput, ended := -1, -1
	for i, tapped := range events {
		switch {
		case tapped.event.GetThreadOutput().GetAgentId() == lead:
			lastOutput = i
		case tapped.event.GetAgentEnded().GetAgentId() == lead &&
			tapped.event.GetAgentEnded().GetReason() == linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED:
			ended = i
		}
	}
	if ended < 0 || ended < lastOutput {
		t.Fatal("AgentEnded with the stop reason did not follow the drained output.")
	}
	for _, source := range append(f.tap.sources(), sprintFiveSource{"the thread", []byte(sprintFiveJoinedText(items))}) {
		if bytes.Contains(source.data, []byte(sprintFiveOutputUnread)) {
			t.Fatalf("The unread suffix appeared in %s.", source.name)
		}
	}
}

func testSprintFiveOutputDisplayAndPath(t *testing.T) {
	label := sprintFiveOutputSafeLabel + " " + sprintFiveOutputFirstSignIn[0]
	f := newSprintFiveOutputFixture(t, sprintFiveOutputOptions{bufferBytes: sprintFiveOutputLargeBuffer, modelLabel: label})
	planted := []sprintFivePlanted{
		{"the first sign-in value", sprintFiveOutputFirstSignIn[0]},
		{"the second sign-in value", sprintFiveOutputFirstSignIn[1]},
	}

	// A folder whose path holds a planted value is refused and not saved.
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("Could not resolve the disposable folder parent.")
	}
	planted0 := filepath.Join(parent, "checkout-"+sprintFiveOutputFirstSignIn[0])
	sprintFiveGitInit(t, planted0)
	key := newPairedID()
	requireAddRefusal(t, finishAdd(t, beginAdd(t, f.projects, f.id, key, planted0)), connect.CodeFailedPrecondition, sprintFiveOutputRefusal)
	if op := readProjectOperation(t, f.db, key); op.state != "failed" || op.failure != "path_not_usable" || op.reply != nil {
		t.Fatal("The folder operation did not record the fixed path refusal.")
	}
	requireProjectRows(t, f.db, 0)
	requireSprintFiveNothingPlanted(t, planted, []sprintFiveSource{
		{"the runner diagnostics", f.runnerLog.bytes()},
		{"the server diagnostics", f.serverLog.bytes()},
	})
	requireSprintFiveNothingPlanted(t, planted, sprintFiveServerRecords(t, f.db))

	f.requireBoundary(t)
	if scalar[int](t, f.db, "SELECT count(*) FROM agents") != 0 {
		t.Fatal("A lead exists after the refused folder.")
	}
	// The description runs before the lead and masks its label.
	choice := f.waitChoice(t)
	models := choice.GetDescription().GetModels()
	if len(models) != 1 || !strings.Contains(models[0].GetLabel(), sprintFiveOutputSafeLabel) {
		t.Fatal("The description lost the safe part of the model label.")
	}
	root, _, _ := gitCheckout(t)
	repository := f.addCheckout(t, root)
	token := f.latestToken(t)
	planted = append(planted, sprintFivePlanted{"the connection token", token})
	marks := f.marks
	lead := f.createLead(t, repository, "paired filter goal", func(string) []byte {
		return sprintFiveOutputDisplayScenario(t, marks, root, token, sprintFiveOutputFirstSignIn[1]).encode(t)
	})
	waitForSprintFiveMarker(t, marks, "token-head-written", nil)
	// The safe head flushes while the end that could continue the token is held back.
	waitFor(t, 10*time.Second, "the flushed safe head", func() bool {
		return slices.ContainsFunc(f.tap.outputs(lead), func(piece sprintFiveWirePiece) bool {
			return strings.HasPrefix(piece.text, sprintFiveOutputSafeHead)
		})
	})
	if os.WriteFile(filepath.Join(marks, "release-token-tail"), nil, 0o600) != nil {
		t.Fatal("Could not release the token tail.")
	}
	waitForSprintFiveMarker(t, marks, "turn-finished", nil)
	f.waitAgent(t, lead, "the filtered turn to end", sprintFiveIdle)
	f.requireNoFixtureError(t)
	items := f.waitThread(t, lead, "the filtered answer and tool call", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool { return item.GetTool() != nil }) &&
			strings.Contains(sprintFiveJoinedText(sprintFiveAgentItems(items, 0)), sprintFiveOutputSafeTail)
	})
	answer := sprintFiveJoinedText(sprintFiveAgentItems(items, 0))
	if !strings.HasPrefix(answer, sprintFiveOutputVisibleHead()) || !strings.HasSuffix(answer, sprintFiveOutputSafeTail) {
		t.Fatal("The masked answer lost its safe control text.")
	}
	for _, item := range items {
		if title := item.GetTool().GetTitle(); item.GetTool() != nil &&
			(!strings.HasPrefix(title, sprintFiveOutputToolHead) || !strings.HasSuffix(title, sprintFiveOutputToolTail)) {
			t.Fatal("The masked tool title lost its safe fragments.")
		}
	}
	f.run.stop(t)
	requireSprintFiveNothingPlanted(t, planted, f.records(t))
}

func testSprintFiveOutputRotation(t *testing.T) {
	f := newSprintFiveOutputFixture(t, sprintFiveOutputOptions{bufferBytes: sprintFiveOutputLargeBuffer})
	f.requireBoundary(t)
	f.waitChoice(t)
	root, _, _ := gitCheckout(t)
	repository := f.addCheckout(t, root)
	first := f.latestToken(t)
	marks := f.marks
	lead := f.createLead(t, repository, "paired rotation goal", func(string) []byte {
		return sprintFiveOutputRotationScenario(t, marks, root, first).encode(t)
	})
	waitForSprintFiveMarker(t, marks, "first-written", nil)
	f.waitThread(t, lead, "the first agent text", func(items []*webv1.ThreadItem) bool {
		return strings.Contains(sprintFiveJoinedText(sprintFiveAgentItems(items, 0)), " first-tail")
	})

	// Change the sign-in while the agent still writes, then hold the suffix in the buffer.
	f.writeSignIn(t, sprintFiveOutputSecondSignIn)
	f.cut(t)
	if os.WriteFile(filepath.Join(marks, "release-rotated"), nil, 0o600) != nil {
		t.Fatal("Could not release the rotated suffix.")
	}
	planted := []sprintFivePlanted{
		{"the first sign-in value", sprintFiveOutputFirstSignIn[0]},
		{"the second sign-in value", sprintFiveOutputFirstSignIn[1]},
		{"the rotated first sign-in value", sprintFiveOutputSecondSignIn[0]},
		{"the rotated second sign-in value", sprintFiveOutputSecondSignIn[1]},
		{"the first connection token", first},
	}
	waitFor(t, 30*time.Second, "the held suffix in the durable buffer", func() bool {
		buffered, _ := readSprintFiveBuffer(t, f.opts.StateDir)
		return slices.ContainsFunc(buffered, func(event sprintFiveBuffered) bool {
			return strings.Contains(event.event.GetThreadOutput().GetText().GetText(), "rotated-tail")
		})
	})
	_, raw := readSprintFiveBuffer(t, f.opts.StateDir)
	requireSprintFiveNothingPlanted(t, planted, []sprintFiveSource{{"the held buffer", raw}})

	f.restore(t, "the stream after the held suffix")
	second := f.latestToken(t)
	if second == first {
		t.Fatal("The reconnected stream kept the first connection token.")
	}
	planted = append(planted, sprintFivePlanted{"the second connection token", second})
	items := f.waitThread(t, lead, "the rotated suffix after reconnect", func(items []*webv1.ThreadItem) bool {
		return strings.HasSuffix(sprintFiveJoinedText(sprintFiveAgentItems(items, 0)), " rotated-tail")
	})
	f.waitAgent(t, lead, "the rotated turn to end", sprintFiveIdle)
	f.requireNoFixtureError(t)
	answer := sprintFiveJoinedText(sprintFiveAgentItems(items, 0))
	if !strings.Contains(answer, "first-agent ") || !strings.Contains(answer, "rotated ") {
		t.Fatal("The masked answer lost its safe control text.")
	}
	f.run.stop(t)
	requireSprintFiveNothingPlanted(t, planted, f.records(t))
}

func sprintFiveGitInit(t *testing.T, root string) {
	t.Helper()
	if os.MkdirAll(root, 0o700) != nil || os.WriteFile(filepath.Join(root, "tracked"), []byte("fixture\n"), 0o600) != nil {
		t.Fatal("Could not prepare the disposable folder.")
	}
	for _, args := range [][]string{
		{"init", "--initial-branch=main"}, {"add", "."},
		{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-m", "Fixture"},
	} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		cmd.Env = fixtureGitEnv()
		if cmd.Run() != nil {
			t.Fatal("Could not prepare the disposable Git checkout.")
		}
	}
}
