package agents

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestNativeAnswerChecksTurnAndDeadline checks that an answer reaches a waiting permission hook
// only while the request's turn runs and before its time limit. A later answer denies the request.
func TestNativeAnswerChecksTurnAndDeadline(t *testing.T) {
	t.Parallel()
	running := &nativeTurn{t: &runnerTurn{number: 2}, submitted: true}
	s := &nativeSession{turn: running}
	h := &nativeHookState{r: &Runner{}, s: s, held: map[uint64]*nativeHeld{}}
	holdIn := func(number uint64, turn nativeGateTurn, deadline time.Time) *nativeHeld {
		held := &nativeHeld{number: number, turn: turn, deadline: deadline, expired: "Too late.", answer: make(chan nativeVerdict, 1)}
		h.held[number] = held
		return held
	}
	hold := func(number, turn uint64, deadline time.Time) *nativeHeld {
		return holdIn(number, nativeGateTurn{number: turn}, deadline)
	}
	later, earlier := time.Now().Add(time.Hour), time.Now().Add(-time.Second)
	allow := nativeVerdict{allow: true}

	given := hold(1, 2, later)
	if h.answer(1, allow) != nativeAnswerGiven || !(<-given.answer).allow {
		t.Fatal("an answer within the turn and the limit did not allow the call")
	}
	late := hold(2, 2, earlier)
	if h.answer(2, allow) != nativeAnswerLate || (<-late.answer) != (nativeVerdict{message: "Too late."}) {
		t.Fatal("an answer after the limit was given")
	}
	other := hold(3, 1, later)
	if h.answer(3, allow) != nativeAnswerLate || (<-other.answer).message != nativeTurnText {
		t.Fatal("an answer for an ended turn was given")
	}
	running.cancelled = true
	cancelled := hold(4, 2, later)
	if h.answer(4, allow) != nativeAnswerLate || (<-cancelled.answer).allow {
		t.Fatal("an answer for a cancelled turn was given")
	}
	// A turn that the owner typed is a turn of the gate (rule 15). It has no number, so its
	// identifier tells it from no turn and from the owner's next turn.
	owner := func(id string) *nativeTurn {
		return &nativeTurn{t: newRunnerTurn(0), submitted: true, transcript: nativeTranscriptTurn{terminalID: id}}
	}
	s.turn = owner("first")
	typed := holdIn(5, nativeGateTurn{terminal: "first"}, later)
	if h.answer(5, allow) != nativeAnswerGiven || !(<-typed.answer).allow {
		t.Fatal("an answer within a turn that the owner typed did not allow the call")
	}
	s.turn = nil
	over := holdIn(6, nativeGateTurn{terminal: "first"}, later)
	if h.answer(6, allow) != nativeAnswerLate || (<-over.answer).message != nativeTurnText {
		t.Fatal("an answer after the end of the owner's turn was given")
	}
	s.turn = owner("second")
	next := holdIn(7, nativeGateTurn{terminal: "first"}, later)
	if h.answer(7, allow) != nativeAnswerLate || (<-next.answer).message != nativeTurnText {
		t.Fatal("an answer for the owner's earlier turn was given in the next one")
	}
	if h.answer(9, allow) != nativeAnswerGone || len(h.held) != 0 {
		t.Fatalf("an answer to no request was taken; %d requests are held", len(h.held))
	}
}

func TestNativePermissionEndsWhenItsToolCompletes(t *testing.T) {
	t.Parallel()
	const original = `{"session_id":"session","prompt_id":"prompt","tool_name":"Bash","tool_input":{"command":"make check"}}`
	var hook nativePermissionInput
	if err := json.Unmarshal([]byte(original), &hook); err != nil {
		t.Fatal(err)
	}
	turn := &nativeTurn{t: newRunnerTurn(2), submitted: true}
	r := new(Runner)
	s := &nativeSession{r: r, turn: turn}
	gone := make(chan struct{})
	h := &nativeHookState{r: r, s: s, held: map[uint64]*nativeHeld{
		1: {call: hook.call(), turn: s.gateTurnLocked(), toolDone: make(chan struct{}), answer: make(chan nativeVerdict, 1), deadline: time.Now().Add(time.Minute)},
		2: {gone: gone, answer: make(chan nativeVerdict, 1)},
	}}
	h.finishTerminalPermission([]byte(strings.Replace(original, "make check", "make other", 1)))
	select {
	case <-h.held[1].toolDone:
		t.Fatal("A different tool call closed the pending permission.")
	default:
	}
	h.finishTerminalPermission([]byte(original))
	close(gone)
	for _, number := range []uint64{1, 2} {
		if h.answer(number, nativeVerdict{allow: false}) != nativeAnswerGone {
			t.Fatalf("The ended permission %d accepted a late answer.", number)
		}
	}
}

// TestInteractiveHookDelivery checks the delivery of messages through hooks and the gate's edges
// with the real guard, the built runner program and the stand-in program. The test plays the
// program's hooks itself through the hook program while a typed turn runs (a WAIT prompt), and
// interrupts the stand-in afterwards so that it draws its empty editor again.
//
//   - A message is delivered at least once, and its second hand-over says that it may be a repeat:
//     a hook that ends before its receipt leaves the message owed for the next hook of its turn, or
//     for the next Prompt after its turn ended.
//   - Messages are handed over in the order of their items, once for each item, and an item that
//     a hook took is not handed over again.
//   - A delivery report waits a bounded time after a receipt, and one that did not go out is sent
//     before the end of its turn.
//   - A message belongs to its turn identity: a prompt that the owner types hands it back, a turn
//     that the owner typed takes a message as any other turn (rule 15), and a Steer whose turn
//     changed between its check and its enqueue leaves the message with the server.
//   - The program's cap counts confirmed continuations, and a tool call that ran or failed resets
//     it: at the ninth Stop in a row a Stop hands nothing over and the turn ends.
//   - A request belongs to its turn: a cancelled turn denies it, and a later answer fails. A turn
//     that the owner typed is such a turn: its request names it by the identifier of its transcript
//     reports, and its end denies the request.
//   - The gate's limit counts from the hook's start, and a held report of the request does not
//     hold the denial.
//   - A permission hook that outlives the program's own limit denies the call (onFailure).
func TestInteractiveHookDelivery(t *testing.T) {
	// Serial. The simulated harness kills the process group of a timed-out permission hook.
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive keeper is unavailable on this operating system")
	}
	build := buildACPFixture(t)
	native := nativeFixture(t)
	var holdAsked, holdSteered atomic.Pointer[chan struct{}]
	var paused atomic.Pointer[chan chan struct{}]
	f := newRunnerFixture(t, build, 2, func(o *Options) {
		o.StartGuard = startGuard
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
		o.nativeGateLimit = 2 * time.Second
		o.nativeReportWait = time.Second
		o.nativeReportFault = func(ctx context.Context, e *linkv1.Event) error {
			held := holdAsked.Load()
			if e.GetMessageDelivered().GetOutcome() == linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED {
				held = holdSteered.Load()
			} else if e.GetRequestAsked() == nil {
				held = nil
			}
			if held == nil {
				return nil
			}
			select {
			case <-*held:
				return nil
			case <-ctx.Done():
				return errors.New("the link had no space for the report")
			}
		}
		o.nativeSteerChecked = func() {
			if wait := paused.Load(); wait != nil {
				release := make(chan struct{})
				*wait <- release
				<-release
			}
		}
	})
	dir := f.repo(t, "lead")
	request := interactiveRequest()
	request.AgentId, request.ResolvedPath, request.Goal = runnerAgent, dir, "Say hello"
	f.admit(t, &linkv1.Command{Id: runnerStart, Action: &linkv1.Command_StartAgent{StartAgent: request}}, nil).require(t, runnerDone)
	waitRow(t, f, "the goal's TurnEnded", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 1 })
	h := f.runner.hookStateOf(runnerStart)
	home, err := agentHarnessHome(f.root, runnerAgent)
	if err != nil {
		t.Fatal(err)
	}
	f.runner.mu.Lock()
	s := f.runner.leads[runnerStart].native
	session := s.id
	f.runner.mu.Unlock()

	input := func(event string, extra map[string]any) []byte {
		fields := map[string]any{"hook_event_name": event, "session_id": session, "cwd": dir}
		maps.Copy(fields, extra)
		data, _ := json.Marshal(fields)
		return data
	}
	// call runs one hook of the program through the hook program, bounded so that a hook that hangs
	// fails the test.
	call := func(event string, extra map[string]any) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		var out, errs bytes.Buffer
		if code := HookMain(ctx, event, h.command.Socket, h.command.Token, bytes.NewReader(input(event, extra)), &out, &errs); code != 0 {
			t.Fatalf("the %s hook ended with %d: %s", event, code, errs.String())
		}
		return out.String()
	}
	// abandon plays a Stop hook whose hand-over ends before its receipt, and returns its output.
	abandon := func() string {
		t.Helper()
		conn, err := net.Dial("unix", h.command.Socket)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		line, _ := json.Marshal(nativeHookRequest{Token: h.command.Token, Kind: "Stop", Input: input("Stop", nil)})
		if _, err := conn.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
		reply, err := bufio.NewReader(conn).ReadString('\n')
		var answered nativeHookReply
		if err != nil || json.Unmarshal([]byte(reply), &answered) != nil || !answered.Receipt {
			t.Fatalf("the hook's answer was %q (%v)", reply, err)
		}
		return answered.Output
	}
	var steers atomic.Int32
	inbox := func() int {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.inbox)
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	admitSteer := func(turn, item uint64, text string) *runnerAction {
		return f.admit(t, &linkv1.Command{Id: fmt.Sprintf("steer-%d-%d", item, steers.Add(1)), Action: &linkv1.Command_Steer{Steer: &linkv1.Steer{
			AgentId: runnerAgent, StartId: runnerStart, Turn: turn, Item: item, Text: text, SteerOnly: true,
		}}}, nil)
	}
	steer := func(turn, item uint64, text string, waiting int) *runnerAction {
		t.Helper()
		action := admitSteer(turn, item, text)
		until("the message "+text+" in the inbox", func() bool { return inbox() == waiting })
		return action
	}
	// refusedOrWaiting waits until a Steer ended or its message waits in the inbox, so that a hook
	// that the test plays next finds a message that a faulty admission let in.
	refusedOrWaiting := func(action *runnerAction) {
		t.Helper()
		until("the Steer's end or its message", func() bool {
			select {
			case <-action.done:
				return true
			default:
				return inbox() == 1
			}
		})
	}
	steered := func(item uint64) int {
		count := 0
		for _, e := range f.reports.snapshot() {
			if e.GetMessageDelivered().GetItem() == item &&
				e.GetMessageDelivered().GetOutcome() == linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED {
				count++
			}
		}
		return count
	}
	index := func(match func(*linkv1.Event) bool) int {
		return slices.IndexFunc(f.reports.snapshot(), match)
	}
	typed := func(turn uint64, text string) {
		t.Helper()
		until("the program to wait for a prompt", func() bool {
			f.runner.mu.Lock()
			defer f.runner.mu.Unlock()
			return s.idleLocked()
		})
		f.prompt(t, runnerStart, turn, text).require(t, runnerDone)
	}
	wait := func(turn uint64) {
		t.Helper()
		typed(turn, "WAIT")
		until("the typed prompt's start", func() bool {
			f.runner.mu.Lock()
			defer f.runner.mu.Unlock()
			return s.gateTurnLocked() == nativeGateTurn{number: turn}
		})
	}
	ended := func(turn uint64) *linkv1.TurnEnded {
		t.Helper()
		return waitRow(t, f, "the end of a turn", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == turn }).GetTurnEnded()
	}
	// redraw interrupts the stand-in, which still shows its work after a Stop that the test played,
	// so that it draws its empty editor.
	redraw := func() {
		t.Helper()
		if err := s.host.Write([]byte("\x1b")); err != nil {
			t.Fatal(err)
		}
	}

	// A hook that ends before its receipt leaves the message owed, marked as a possible repeat.
	// Later messages wait in the order of their items, once each, and the next hook hands all of
	// them over.
	wait(2)
	first := steer(2, 3, "First.", 1)
	if out := abandon(); !strings.Contains(out, "First.") || strings.Contains(out, nativeRepeatLine) {
		t.Fatalf("the abandoned hook's answer was %q", out)
	}
	until("the owed message back in the inbox", func() bool { return inbox() == 1 })
	if steered(3) != 0 {
		t.Fatal("a message that no hook printed was reported as steered")
	}
	third := steer(2, 5, "Third.", 2)
	second := steer(2, 4, "Second.", 3)
	again := steer(2, 4, "Second.", 3)
	out := call("PostToolUse", map[string]any{"tool_name": "Bash", "tool_response": map[string]any{}})
	at := func(text string) int { return strings.Index(out, text) }
	if strings.Count(out, "Second.") != 1 || strings.Count(out, "may be a repeat") != 1 ||
		!(at(nativeRepeatLine) >= 0 && at(nativeRepeatLine) < at("First.") && at("First.") < at("Second.") && at("Second.") < at("Third.")) {
		t.Fatalf("the hook after the tool call printed %q", out)
	}
	for _, action := range []*runnerAction{first, second, again, third} {
		action.require(t, runnerDone)
	}
	if steered(3) != 1 || steered(4) != 1 || steered(5) != 1 {
		t.Fatalf("the messages were reported %d, %d and %d times", steered(3), steered(4), steered(5))
	}
	admitSteer(2, 4, "Second.").require(t, runnerDone)
	if out := call("Stop", nil); out != "" {
		t.Fatalf("a delivered message was handed over again: %q", out)
	}
	ended(2)
	redraw()

	// A delivery report that finds no space waits a bounded time, so the hook ends, and it goes
	// out before the end of its turn.
	wait(6)
	held := make(chan struct{})
	holdSteered.Store(&held)
	fourth := steer(6, 7, "Fourth.", 1)
	if out := call("Stop", nil); !strings.Contains(out, "Fourth.") {
		t.Fatalf("the Stop hook printed %q", out)
	}
	holdSteered.Store(nil)
	close(held)
	if out := call("Stop", nil); out != "" {
		t.Fatalf("the Stop hook printed %q", out)
	}
	ended(6)
	fourth.require(t, runnerDone)
	if steered(7) != 1 || index(func(e *linkv1.Event) bool { return e.GetMessageDelivered().GetItem() == 7 }) >
		index(func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 6 }) {
		t.Fatalf("the message was reported %d times, or after its turn's end", steered(7))
	}
	redraw()

	// A message whose hand-over ended without a receipt stays with its turn when the owner types a
	// prompt during it: the program queues that prompt and the turn goes on (finding 7 of the review
	// of issue 1913, part A). The turn's next hook hands the message over again, and says that it may
	// be a repeat. The owner's queued turn then takes a message of its own (rule 15).
	wait(8)
	fifth := steer(8, 9, "Fifth.", 1)
	abandon()
	until("the owed message back in the inbox", func() bool { return inbox() == 1 })
	call("UserPromptSubmit", map[string]any{"prompt": "Typed by the owner."})
	time.Sleep(100 * time.Millisecond)
	select {
	case <-fifth.done:
		t.Fatal("the owner's queued prompt sent the running turn's message back")
	default:
	}
	f.runner.mu.Lock()
	gate := s.gateTurnLocked()
	f.runner.mu.Unlock()
	if inbox() != 1 || gate != (nativeGateTurn{number: 8}) {
		t.Fatalf("after the owner's queued prompt the inbox holds %d and the hooks name %+v", inbox(), gate)
	}
	if out := call("Stop", nil); !strings.Contains(out, "Fifth.") || !strings.Contains(out, nativeRepeatLine) {
		t.Fatalf("the Stop hook of the running turn printed %q", out)
	}
	fifth.require(t, runnerDone)
	if out := call("Stop", nil); out != "" {
		t.Fatalf("the Stop hook printed %q", out)
	}
	ended(8)
	// The program runs the owner's queued prompt after that turn's Stop, as a turn of its own with
	// a Stop of its own and no second prompt hook (issue 1913).
	until("the owner's queued turn", func() bool {
		f.runner.mu.Lock()
		defer f.runner.mu.Unlock()
		return s.gateTurnLocked().terminal != ""
	})
	late := steer(8, 10, "Late.", 1)
	if out := call("Stop", nil); !strings.Contains(out, "Late.") || strings.Contains(out, "Fifth.") {
		t.Fatalf("the Stop hook of a turn that the owner typed printed %q", out)
	}
	late.require(t, runnerDone)
	if steered(9) != 1 || steered(10) != 1 {
		t.Fatalf("the messages were reported %d and %d times", steered(9), steered(10))
	}
	if out := call("Stop", nil); out != "" {
		t.Fatalf("the Stop hook of the owner's queued turn printed %q", out)
	}
	redraw()

	// A Steer whose turn changes between its check and its enqueue leaves the message with the
	// server. The turn changes at its Stop: a prompt that the owner types during a turn waits in
	// the program's queue and leaves the turn open (issue 1913).
	wait(11)
	checked := make(chan chan struct{}, 1)
	paused.Store(&checked)
	crossing := admitSteer(11, 12, "Crossing.")
	release := <-checked
	paused.Store(nil)
	if out := call("Stop", nil); out != "" {
		t.Fatalf("the Stop hook printed %q", out)
	}
	ended(11)
	close(release)
	refusedOrWaiting(crossing)
	crossing.require(t, runnerDone)
	if steered(12) != 0 {
		t.Fatal("a message crossed into the next turn")
	}
	redraw()

	// The cap counts confirmed continuations, and a failed tool call resets it.
	wait(20)
	item := uint64(21)
	next := func() *runnerAction {
		action := steer(20, item, fmt.Sprintf("Continue %d.", item), 1)
		item++
		return action
	}
	continued := func(count int) {
		t.Helper()
		for i := range count {
			action := next()
			if out := call("Stop", nil); !strings.Contains(out, `"decision":"block"`) {
				t.Fatalf("the Stop hook %d printed %q", i+1, out)
			}
			action.require(t, runnerDone)
		}
	}
	abandoned := next()
	abandon()
	until("the owed message back in the inbox", func() bool { return inbox() == 1 })
	if out := call("Stop", nil); !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("the Stop hook after an abandoned one printed %q", out)
	}
	abandoned.require(t, runnerDone)
	continued(nativeStopCap - 1)
	call("PostToolUseFailure", map[string]any{"tool_name": "Bash", "error": "exit 1"})
	continued(nativeStopCap)
	last := next()
	if out := call("Stop", nil); out != "" {
		t.Fatalf("the ninth Stop hook printed %q", out)
	}
	last.require(t, runnerDone)
	if steered(item-1) != 0 || ended(20).GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		t.Fatal("the message at the cap was reported as steered, or the turn did not end")
	}
	redraw()

	// A cancelled turn denies its request, and a later answer fails.
	wait(40)
	permission := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "make check"}}
	denied := make(chan string, 1)
	go func() {
		var out, errs bytes.Buffer
		HookMain(t.Context(), "PermissionRequest", h.command.Socket, h.command.Token,
			bytes.NewReader(input("PermissionRequest", permission)), &out, &errs)
		denied <- out.String()
	}()
	waitRow(t, f, "the first request", func(e *linkv1.Event) bool { return e.GetRequestAsked().GetRequest() == 1 })
	f.admit(t, &linkv1.Command{Id: "cancel-40", Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 40,
	}}}, nil)
	select {
	case out := <-denied:
		if !strings.Contains(out, `"behavior":"deny"`) || !strings.Contains(out, nativeTurnText) {
			t.Fatalf("the request of a cancelled turn printed %q", out)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the request of a cancelled turn was not denied")
	}
	waitRow(t, f, "the first request's close", func(e *linkv1.Event) bool { return e.GetRequestClosed().GetRequest() == 1 })
	f.admit(t, &linkv1.Command{Id: "answer-late", Action: &linkv1.Command_AnswerRequest{AnswerRequest: &linkv1.AnswerRequest{
		AgentId: runnerAgent, StartId: runnerStart, Request: 1,
		Answer: &linkv1.AnswerRequest_Decision{Decision: linkv1.RequestDecision_REQUEST_DECISION_ALLOW},
	}}}, nil).require(t, linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED)
	ended(40)

	// A report of the request that the link holds does not hold the denial at the gate's limit.
	wait(42)
	asked := make(chan struct{})
	holdAsked.Store(&asked)
	began := time.Now()
	out = call("PermissionRequest", permission)
	if !strings.Contains(out, `"behavior":"deny"`) || !strings.Contains(out, "time limit of 2 seconds") || time.Since(began) > 5*time.Second {
		t.Fatalf("the request printed %q after %v", out, time.Since(began))
	}
	holdAsked.Store(nil)
	close(asked)
	waitRow(t, f, "the second request's close", func(e *linkv1.Event) bool { return e.GetRequestClosed().GetRequest() == 2 })
	if index(func(e *linkv1.Event) bool { return e.GetRequestAsked().GetRequest() == 2 }) >
		index(func(e *linkv1.Event) bool { return e.GetRequestClosed().GetRequest() == 2 }) {
		t.Fatal("the request closed before it was asked")
	}
	call("Stop", nil)
	ended(42)
	redraw()

	// A permission hook that outlives the program's own limit denies the call: the stand-in caps the
	// hooks' time limits at half a second here, below the gate's limit.
	if err := os.WriteFile(filepath.Join(home, "fake-timeout"), []byte("0.5"), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(44, "ASK late")
	waitRow(t, f, "the third request", func(e *linkv1.Event) bool { return e.GetRequestAsked().GetRequest() == 3 })
	ended(44)
	var failed bool
	data, _ := os.ReadFile(filepath.Join(home, "fake-outputs.jsonl"))
	for _, row := range bytes.Split(data, []byte("\n")) {
		var output struct{ Event, Failure, Decision string }
		if json.Unmarshal(row, &output) == nil && output.Event == "PermissionRequest" {
			failed = output.Failure == "timeout" && output.Decision == "deny"
		}
	}
	if !failed {
		t.Fatalf("the timed-out permission hook did not deny the call: %s", data)
	}

	// A request in a turn that the owner typed names the turn by the identifier of its transcript
	// reports, and the end of that turn retires it as the end of a keeper's turn does (rule 15).
	until("the program to wait for a prompt", func() bool {
		f.runner.mu.Lock()
		defer f.runner.mu.Unlock()
		return s.idleLocked()
	})
	call("UserPromptSubmit", map[string]any{"prompt": "Asked by the owner."})
	go func() {
		var out, errs bytes.Buffer
		HookMain(t.Context(), "PermissionRequest", h.command.Socket, h.command.Token,
			bytes.NewReader(input("PermissionRequest", permission)), &out, &errs)
		denied <- out.String()
	}()
	owned := waitRow(t, f, "the request of the owner's turn", func(e *linkv1.Event) bool {
		return e.GetRequestAsked().GetTerminalTurnId() != ""
	}).GetRequestAsked()
	opened := index(func(e *linkv1.Event) bool {
		return e.GetThreadOutput().GetOwnerPrompt() == "Asked by the owner." && e.GetThreadOutput().GetTerminalTurnId() == owned.GetTerminalTurnId()
	})
	if owned.GetTurn() != 0 || opened < 0 {
		t.Fatalf("the request of the owner's turn is %v", owned)
	}
	call("Stop", nil)
	select {
	case out := <-denied:
		if !strings.Contains(out, `"behavior":"deny"`) || !strings.Contains(out, nativeTurnText) {
			t.Fatalf("the request of an ended turn of the owner printed %q", out)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the request of an ended turn of the owner was not denied")
	}
	waitRow(t, f, "the close of the owner's request", func(e *linkv1.Event) bool { return e.GetRequestClosed().GetRequest() == owned.GetRequest() })
	f.admit(t, &linkv1.Command{Id: "answer-owner-late", Action: &linkv1.Command_AnswerRequest{AnswerRequest: &linkv1.AnswerRequest{
		AgentId: runnerAgent, StartId: runnerStart, Request: owned.GetRequest(),
		Answer: &linkv1.AnswerRequest_Decision{Decision: linkv1.RequestDecision_REQUEST_DECISION_ALLOW},
	}}}, nil).require(t, linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED)

	f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
	waitRow(t, f, "AgentEnded", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
}
