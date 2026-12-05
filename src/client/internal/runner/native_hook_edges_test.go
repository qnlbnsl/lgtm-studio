package runner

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
	running := &nativeTurn{t: &runnerTurn{number: 2}, submitted: true}
	s := &nativeSession{turn: running}
	h := &nativeHookState{r: &Runner{}, s: s, held: map[uint64]*nativeHeld{}}
	hold := func(number, turn uint64, deadline time.Time) *nativeHeld {
		held := &nativeHeld{number: number, turn: turn, deadline: deadline, expired: "Too late.", answer: make(chan nativeVerdict, 1)}
		h.held[number] = held
		return held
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
	if h.answer(9, allow) != nativeAnswerGone || len(h.held) != 0 {
		t.Fatalf("an answer to no request was taken; %d requests are held", len(h.held))
	}
}

// TestInteractiveHookDelivery checks the delivery of messages through hooks and the gate's edges
// with the real guard, the built client program and the stand-in program. The test plays the
// program's hooks itself through the hook program while a typed turn runs (a WAIT prompt).
//
//   - A message counts as delivered only when the hook program printed it: a hook that ends
//     before its receipt leaves the message owed, and the next hook hands it over, once.
//   - Messages are handed over in the order of their items, once for each item, and an item that
//     a hook took is not handed over again.
//   - A delivery report that fails is sent again.
//   - A message belongs to its turn: a prompt that the owner types hands it back to the server.
//   - At the program's cap of eight continued turns, a Stop hands nothing over and the turn ends.
//   - A request belongs to its turn: a cancelled turn denies it, and a later answer fails.
//   - The gate's limit counts from the hook's start, and a held report of the request does not
//     hold the denial.
//   - A permission hook that outlives the program's own limit denies the call (onFailure).
func TestInteractiveHookDelivery(t *testing.T) {
	if !InteractiveHarness(claudeHarness) {
		t.Skip("the interactive mode is proven on Linux only")
	}
	build := buildACPFixture(t)
	native := nativeFixture(t)
	var hold atomic.Pointer[chan struct{}]
	var failSteered atomic.Int32
	f := newRunnerFixture(t, build, 2, func(o *Options) {
		o.StartGuard = startGuard
		o.Env = append(o.Env, "PATH=/usr/bin:/bin")
		o.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return native, nil }
		o.nativeGateLimit = 2 * time.Second
		o.nativeReportFault = func(e *linkv1.Event) error {
			if e.GetRequestAsked() != nil {
				if held := hold.Load(); held != nil {
					<-*held
				}
			}
			if e.GetMessageDelivered().GetOutcome() == linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED &&
				failSteered.Add(-1) >= 0 {
				return errors.New("the link refused the report")
			}
			return nil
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

	input := func(event string, extra map[string]any) []byte {
		fields := map[string]any{"hook_event_name": event, "session_id": "s", "cwd": dir}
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
	steer := func(turn, item uint64, text string, waiting int) *runnerAction {
		t.Helper()
		action := f.admit(t, &linkv1.Command{Id: fmt.Sprintf("steer-%d-%d", item, steers.Add(1)), Action: &linkv1.Command_Steer{Steer: &linkv1.Steer{
			AgentId: runnerAgent, StartId: runnerStart, Turn: turn, Item: item, Text: text, SteerOnly: true,
		}}}, nil)
		until("the message "+text+" in the inbox", func() bool { return inbox() == waiting })
		return action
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
			l := f.runner.leads[runnerStart]
			return l != nil && l.native != nil && l.native.idleLocked()
		})
		f.prompt(t, runnerStart, turn, text).require(t, runnerDone)
	}
	wait := func(turn uint64) {
		t.Helper()
		typed(turn, "WAIT")
		until("the typed prompt's start", func() bool {
			f.runner.mu.Lock()
			defer f.runner.mu.Unlock()
			return f.runner.leads[runnerStart].native.gateTurnLocked() == turn
		})
	}
	ended := func(turn uint64) *linkv1.TurnEnded {
		t.Helper()
		return waitRow(t, f, "the end of a turn", func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == turn }).GetTurnEnded()
	}

	// A hook that ends before its receipt leaves the message owed. Later messages wait in the order
	// of their items, once each, and the next hook hands all of them over.
	wait(2)
	first := steer(2, 3, "First.", 1)
	conn, err := net.Dial("unix", h.command.Socket)
	if err != nil {
		t.Fatal(err)
	}
	line, _ := json.Marshal(nativeHookRequest{Token: h.command.Token, Kind: "Stop", Input: input("Stop", nil)})
	if _, err := conn.Write(append(line, '\n')); err != nil {
		t.Fatal(err)
	}
	reply, err := bufio.NewReader(conn).ReadString('\n')
	var answered nativeHookReply
	if err != nil || json.Unmarshal([]byte(reply), &answered) != nil || !answered.Receipt || !strings.Contains(answered.Output, "First.") {
		t.Fatalf("the hook's answer was %q (%v)", reply, err)
	}
	_ = conn.Close()
	until("the owed message back in the inbox", func() bool { return inbox() == 1 })
	if steered(3) != 0 {
		t.Fatal("a message that no hook printed was reported as steered")
	}
	third := steer(2, 5, "Third.", 2)
	second := steer(2, 4, "Second.", 3)
	again := steer(2, 4, "Second.", 3)
	out := call("PostToolUse", map[string]any{"tool_name": "Bash", "tool_response": map[string]any{}})
	at := func(text string) int { return strings.Index(out, text) }
	if strings.Count(out, "Second.") != 1 || !(at("First.") >= 0 && at("First.") < at("Second.") && at("Second.") < at("Third.")) {
		t.Fatalf("the hook after the tool call printed %q", out)
	}
	for _, action := range []*runnerAction{first, second, again, third} {
		action.require(t, runnerDone)
	}
	if steered(3) != 1 || steered(4) != 1 || steered(5) != 1 {
		t.Fatalf("the messages were reported %d, %d and %d times", steered(3), steered(4), steered(5))
	}
	f.admit(t, &linkv1.Command{Id: "steer-repeat", Action: &linkv1.Command_Steer{Steer: &linkv1.Steer{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 2, Item: 4, Text: "Second.", SteerOnly: true,
	}}}, nil).require(t, runnerDone)
	if out := call("Stop", nil); out != "" {
		t.Fatalf("a delivered message was handed over again: %q", out)
	}
	ended(2)

	// A report that fails is sent again, and the text is handed over once.
	wait(6)
	failSteered.Store(1)
	fourth := steer(6, 7, "Fourth.", 1)
	if out := call("Stop", nil); !strings.Contains(out, "Fourth.") {
		t.Fatalf("the Stop hook printed %q", out)
	}
	fourth.require(t, runnerDone)
	if steered(7) != 1 || failSteered.Load() >= 0 {
		t.Fatalf("the message was reported %d times", steered(7))
	}
	if out := call("Stop", nil); out != "" {
		t.Fatalf("the Stop hook printed %q", out)
	}
	ended(6)

	// A prompt that the owner types begins another turn and hands the message back.
	wait(8)
	fifth := steer(8, 9, "Fifth.", 1)
	call("UserPromptSubmit", map[string]any{"prompt": "Typed by the owner."})
	fifth.require(t, runnerDone)
	if out := call("Stop", nil); out != "" || steered(9) != 0 {
		t.Fatalf("a message of an ended turn reached the next turn: %q", out)
	}
	ended(8)

	// The program ends a turn at its ninth Stop in a row, so the keeper hands nothing over there.
	wait(10)
	for i := range uint64(nativeStopCap) {
		action := steer(10, 11+i, "Continue.", 1)
		if out := call("Stop", nil); !strings.Contains(out, `"decision":"block"`) {
			t.Fatalf("the Stop hook %d printed %q", i+1, out)
		}
		action.require(t, runnerDone)
	}
	ninth := steer(10, 19, "Ninth.", 1)
	if out := call("Stop", nil); out != "" {
		t.Fatalf("the ninth Stop hook printed %q", out)
	}
	ninth.require(t, runnerDone)
	if steered(19) != 0 || ended(10).GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		t.Fatal("the message at the cap was reported as steered, or the turn did not end")
	}

	// A cancelled turn denies its request, and a later answer fails.
	wait(20)
	permission := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "make check"}}
	denied := make(chan string, 1)
	go func() {
		var out, errs bytes.Buffer
		HookMain(t.Context(), "PermissionRequest", h.command.Socket, h.command.Token,
			bytes.NewReader(input("PermissionRequest", permission)), &out, &errs)
		denied <- out.String()
	}()
	waitRow(t, f, "the first request", func(e *linkv1.Event) bool { return e.GetRequestAsked().GetRequest() == 1 })
	f.admit(t, &linkv1.Command{Id: "cancel-20", Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
		AgentId: runnerAgent, StartId: runnerStart, Turn: 20,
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
	ended(20)

	// A report of the request that the link holds does not hold the denial at the gate's limit.
	wait(22)
	held := make(chan struct{})
	hold.Store(&held)
	began := time.Now()
	out = call("PermissionRequest", permission)
	if !strings.Contains(out, `"behavior":"deny"`) || !strings.Contains(out, "time limit of 2 seconds") || time.Since(began) > 5*time.Second {
		t.Fatalf("the request printed %q after %v", out, time.Since(began))
	}
	hold.Store(nil)
	close(held)
	waitRow(t, f, "the second request's close", func(e *linkv1.Event) bool { return e.GetRequestClosed().GetRequest() == 2 })
	if index(func(e *linkv1.Event) bool { return e.GetRequestAsked().GetRequest() == 2 }) >
		index(func(e *linkv1.Event) bool { return e.GetRequestClosed().GetRequest() == 2 }) {
		t.Fatal("the request closed before it was asked")
	}
	call("Stop", nil)
	ended(22)

	// A permission hook that outlives the program's own limit denies the call: the stand-in caps the
	// hooks' time limits at half a second here, below the gate's limit.
	if err := os.WriteFile(filepath.Join(home, "fake-timeout"), []byte("0.5"), 0o600); err != nil {
		t.Fatal(err)
	}
	typed(24, "ASK late")
	waitRow(t, f, "the third request", func(e *linkv1.Event) bool { return e.GetRequestAsked().GetRequest() == 3 })
	ended(24)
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

	f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
	waitRow(t, f, "AgentEnded", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
}
