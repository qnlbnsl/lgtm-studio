package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

const (
	runnerFinished    = linkv1.TurnOutcome_TURN_OUTCOME_FINISHED
	runnerCancelled   = linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED
	runnerInterrupted = linkv1.CommandOutcome_COMMAND_OUTCOME_INTERRUPTED
	runnerIgnored     = linkv1.AgentReportReason_AGENT_REPORT_REASON_CANCEL_IGNORED
)

// Serial: it reopens a runner and recovers it, and recovery must confirm that its process groups
// exited; a sibling test's fork can hold the group's lease past the recovery wait.
func TestSprint5TurnCancellation(t *testing.T) {
	build := buildACPFixture(t)
	t.Run("withheld later prompt writes zero bytes and keeps the session", func(t *testing.T) {
		f := newRunnerFixture(t, build, 2)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).reply(acpFields{"stopReason": "end_turn"}).
			turn(runnerNext).mark("successor-read").reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.turnEnded(t, runnerStart, 1, runnerFinished)
		wire := f.wire(t, runnerStart)
		baseline := wire.promptBytes.Load()
		gate := f.gate("before-prompt-write", runnerAgent, runnerStart, 2)
		prompt := f.prompt(t, runnerStart, 2, "Withhold this message.")
		f.waitGate(t, gate)
		cancel := f.cancel(t, "withhold-later", runnerStart, 2)
		cancel.require(t, runnerDone)
		f.requireTerminalBefore(t, cancel, 2, runnerCancelled)
		gate.open()
		prompt.require(t, runnerFail)
		requireRunnerWithheld(t, wire.promptBytes.Load()-baseline, wire.cancelWrites.Load())
		f.prompt(t, runnerStart, 3, runnerNext).require(t, runnerDone)
		f.marker(t, dir, "successor-read")
		f.turnEnded(t, runnerStart, 3, runnerFinished)
		if wire.sessionWrites.Load() != 1 {
			t.Fatal("withholding a prompt replaced the established session")
		}
	})

	// Post-build review of item 7, finding 2: only the withheld flag refuses the write
	// while the cancelled terminal report of the turn still waits for its number.
	t.Run("a prompt withheld behind an unnumbered earlier terminal report writes zero bytes", func(t *testing.T) {
		f := newRunnerFixture(t, build, 2)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("first-read").wait("first-reply").
			reply(acpFields{"stopReason": "end_turn"}).turn(runnerNext).mark("successor-read").
			reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.marker(t, dir, "first-read")
		first := f.reports.block(func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 1 })
		f.release(t, dir, "first-reply")
		f.waitAttempt(t, first)
		wire := f.wire(t, runnerStart)
		baseline := wire.promptBytes.Load()
		prompt := f.prompt(t, runnerStart, 2, "Withhold this message.")
		cancel := f.cancel(t, "withhold-behind-report", runnerStart, 2)
		f.waitTurn(t, runnerStart, 2, func(turn *runnerTurn) bool { return turn.withheld })
		prompt.pending(t)
		cancel.pending(t)
		second := f.reports.block(func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 2 })
		f.reports.wake()
		f.turnEnded(t, runnerStart, 1, runnerFinished)
		if e := f.waitAttempt(t, second).GetTurnEnded(); e.GetOutcome() != runnerCancelled {
			t.Fatal("the withheld turn did not try to append its cancelled terminal report")
		}
		prompt.require(t, runnerFail)
		requireRunnerWithheld(t, wire.promptBytes.Load()-baseline, wire.cancelWrites.Load())
		cancel.pending(t)
		f.reports.unblock()
		cancel.require(t, runnerDone)
		f.requireTerminalBefore(t, cancel, 2, runnerCancelled)
		f.prompt(t, runnerStart, 3, runnerNext).require(t, runnerDone)
		f.marker(t, dir, "successor-read")
		f.turnEnded(t, runnerStart, 3, runnerFinished)
		if wire.sessionWrites.Load() != 1 {
			t.Fatal("withholding a prompt replaced the established session")
		}
	})

	for _, name := range []string{"during setup", "at the first goal byte"} {
		t.Run("interrupt initial goal "+name, func(t *testing.T) {
			f := newRunnerFixture(t, build, 3)
			dir := f.repo(t, "lead")
			f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("forbidden-goal").wait("stay"), true)
			var gate *runnerGate
			if name == "during setup" {
				gate = f.gate("after-guard-spawn", runnerAgent, runnerStart, 0)
			} else {
				gate = f.gate("before-prompt-write", runnerAgent, runnerStart, 1)
			}
			start := f.start(t, runnerAgent, runnerStart, dir, nil)
			f.waitGate(t, gate)
			f.liveChild(t, dir, runnerStart)
			f.requireHeld(t, runnerStart, runnerRun, true)
			cancel := f.cancel(t, "withhold-initial", runnerStart, 1)
			f.gone(t, runnerStart)
			gate.open()
			f.reports.interruptedReceipts(t, start, cancel)
			f.requireRefusal(t, runnerStart)
			requireRunnerWithheld(t, f.wire(t, runnerStart).promptBytes.Load(), f.wire(t, runnerStart).cancelWrites.Load())
			f.noMarker(t, dir, "forbidden-goal")
			f.requireNoReports(t)
			f.requireHeld(t, runnerStart, runnerRun, false)

			f.reopen(t)
			f.requireHeld(t, runnerStart, runnerRun, false)
			f.requireNoReports(t)
			f.start(t, "competing-lead", "competing-start", dir, nil).require(t, runnerFail)
			f.failedStart(t, "competing-lead", "competing-start", f.opts.RunID, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
			if f.launches("competing-start") != 0 {
				t.Fatal("the interrupted start's checkout was reused before an exact stop")
			}
			f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
			f.ended(t, runnerAgent, runnerStart, runnerRun, runnerStop)
			f.requireUnheld(t, runnerStart)
		})
	}

	t.Run("written cancellation replays terminal evidence and leaves a successor untouched", func(t *testing.T) {
		f := newRunnerFixture(t, build, 2)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("first-read").
			expect("session/cancel", runnerCancelParams()).mark("cancel-read").wait("cancel-reply").
			reply(acpFields{"stopReason": "cancelled"}).turn(runnerNext).mark("successor-read").
			wait("successor-reply").reply(acpFields{"stopReason": "end_turn"}).wait("stay"), true)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.marker(t, dir, "first-read")
		cancel := f.cancel(t, "cancel-written", runnerStart, 1)
		f.marker(t, dir, "cancel-read")
		cancel.require(t, runnerDone)
		grace := f.clock.active(t, f.ctx)
		f.release(t, dir, "cancel-reply")
		terminal := f.turnEnded(t, runnerStart, 1, runnerCancelled)

		full := f.reports.block(func(e *linkv1.Event) bool { return e.GetTurnEnded().GetTurn() == 1 })
		replay := f.cancel(t, "cancel-again", runnerStart, 1)
		repeated := f.waitAttempt(t, full)
		if !proto.Equal(terminal, repeated.GetTurnEnded()) {
			t.Fatal("fresh cancellation did not replay the exact terminal evidence")
		}
		replay.pending(t)
		f.reports.unblock()
		replay.require(t, runnerDone)
		f.requireTerminalBefore(t, replay, 1, runnerCancelled)
		f.prompt(t, runnerStart, 2, runnerNext).require(t, runnerDone)
		f.marker(t, dir, "successor-read")

		f.cancel(t, "stale-cancel", runnerStart, 1).complete(t)
		// A timer can deliver its tick concurrently with being stopped.
		grace.fire()
		requireRunnerNoSuccessorCancel(t, f.wire(t, runnerStart).cancelWrites.Load())
		f.requireNoRelease(t, runnerStart)
		f.release(t, dir, "successor-reply")
		f.turnEnded(t, runnerStart, 2, runnerFinished)
		f.liveChild(t, dir, runnerStart)
		if f.wire(t, runnerStart).sessionWrites.Load() != 1 {
			t.Fatal("a written cancellation replaced the session")
		}
	})

	t.Run("missing exact turn evidence tears down before done", func(t *testing.T) {
		f := newRunnerFixture(t, build, 2)
		dir := f.repo(t, "lead")
		f.running(t, dir)
		f.liveChild(t, dir, runnerStart)
		f.cancelEndsAfterExit(t, "missing-turn", 9, runnerOther)
	})

	t.Run("uncertain prompt write tears down before done", func(t *testing.T) {
		f := newRunnerFixture(t, build, 2)
		dir := f.repo(t, "lead")
		f.running(t, dir)
		f.liveChild(t, dir, runnerStart)
		wire := f.wire(t, runnerStart)
		wire.breakNextPrompt.Store(true)
		full := f.reports.block(func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
		prompt := f.prompt(t, runnerStart, 2, runnerNext)
		e := f.waitAttempt(t, full)
		f.requireTeardown(t, e, runnerOther)
		prompt.pending(t)
		if wire.partialBytes.Load() == 0 {
			t.Fatal("the partial prompt failure did not write a prefix to the pipe")
		}
		f.reports.unblock()
		prompt.require(t, runnerDone)
		f.ended(t, runnerAgent, runnerStart, runnerRun, runnerOther)
	})

	t.Run("delivered cancellation expires while the reader is parked", func(t *testing.T) {
		f := newRunnerFixture(t, build, 2)
		dir := f.repo(t, "lead")
		text := strings.Repeat("界é", 48000)
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("first-read").
			expect("session/cancel", runnerCancelParams()).mark("cancel-read").
			frame(runnerText(text)).wait("stay"), true)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.marker(t, dir, "first-read")
		f.liveChild(t, dir, runnerStart)
		full := f.reports.block(func(e *linkv1.Event) bool { return e.GetThreadOutput().GetText() != nil })
		parked := f.gate("output-backpressured", runnerAgent, runnerStart, 0)
		parked.open()
		cancel := f.cancel(t, "ignored-cancel", runnerStart, 1)
		f.marker(t, dir, "cancel-read")
		cancel.require(t, runnerDone)
		f.waitAttempt(t, full)
		f.waitGate(t, parked)
		grace := f.clock.active(t, f.ctx)
		f.liveChild(t, dir, runnerStart)
		grace.fire()
		f.gone(t, runnerStart)
		f.requireNoRelease(t, runnerStart)
		if f.accepted.Load() == 0 {
			t.Fatal("the parked reader had accepted no output before teardown")
		}
		f.reports.unblock()
		f.waitReport(t, func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
		f.ended(t, runnerAgent, runnerStart, runnerRun, runnerIgnored)
		f.requireSafeRelease(t)
		requireRunnerCancelDrain(t, f.reports.snapshot(), text, f.accepted.Load())
	})

	t.Run("an observed terminal reply wins while its append is held", func(t *testing.T) {
		f := newRunnerFixture(t, build, 2)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("first-read").
			expect("session/cancel", runnerCancelParams()).mark("cancel-read").wait("reply").
			reply(acpFields{"stopReason": "cancelled"}).turn(runnerNext).mark("successor-read").
			reply(acpFields{"stopReason": "end_turn"}).wait("stay"), true)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.marker(t, dir, "first-read")
		cancel := f.cancel(t, "terminal-wins", runnerStart, 1)
		f.marker(t, dir, "cancel-read")
		cancel.require(t, runnerDone)
		grace := f.clock.active(t, f.ctx)
		full := f.reports.block(func(e *linkv1.Event) bool { return e.GetTurnEnded() != nil })
		f.release(t, dir, "reply")
		e := f.waitAttempt(t, full)
		if e.GetTurnEnded().GetOutcome() != runnerCancelled {
			t.Fatal("the terminal reply was not observed before grace expiry")
		}
		grace.fire()
		f.reports.unblock()
		f.turnEnded(t, runnerStart, 1, runnerCancelled)
		f.prompt(t, runnerStart, 2, runnerNext).require(t, runnerDone)
		f.marker(t, dir, "successor-read")
		f.turnEnded(t, runnerStart, 2, runnerFinished)
		f.liveChild(t, dir, runnerStart)
		f.requireNoRelease(t, runnerStart)
	})

	t.Run("a partial pipe write cannot block cancel writer acquisition", func(t *testing.T) {
		f := newRunnerFixture(t, build, 2)
		dir := f.repo(t, "lead")
		f.running(t, dir)
		f.liveChild(t, dir, runnerStart)
		wire := f.wire(t, runnerStart)
		wire.splitNextPrompt.Store(true)
		full := f.reports.block(func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
		// Escaping this valid-sized message makes its protocol frame wider than the native pipe.
		prompt := f.prompt(t, runnerStart, 2, strings.Repeat("\u0001", 32767)+"x")
		if !guardFixtureWait(f.ctx, func() bool { return wire.partialBytes.Load() > 0 }) {
			t.Fatal("the blocked prompt did not put a prefix into the native pipe")
		}
		prompt.pending(t)
		cancel := f.cancel(t, "blocked-writer", runnerStart, 2)
		deadline := f.clock.active(t, f.ctx)
		cancel.pending(t)
		f.liveChild(t, dir, runnerStart)
		deadline.fire()
		e := f.waitAttempt(t, full)
		f.requireTeardown(t, e, runnerOther)
		cancel.pending(t)
		prompt.pending(t)
		if wire.cancelWrites.Load() != 0 {
			t.Fatal("a cancel frame was delivered through an uncertain partial prompt")
		}
		f.reports.unblock()
		cancel.require(t, runnerDone)
		prompt.require(t, runnerDone)
		f.ended(t, runnerAgent, runnerStart, runnerRun, runnerOther)
	})
}

func runnerCancelParams() acpFields { return acpFields{"sessionId": acpFixtureSession} }

// Item 8 commits the two receipts in this order after item 7 supplies the outcomes.
func (d *runnerLinkDouble) interruptedReceipts(t *testing.T, start, cancel *runnerAction) {
	t.Helper()
	start.require(t, runnerInterrupted)
	cancel.require(t, runnerDone)
	if !start.refused || !cancel.refused || start.watermark != 0 || cancel.watermark != 0 {
		t.Fatal("the interrupted start and its cancel did not resolve after refusal and without reports")
	}
}

func (f *runnerFixture) cancel(t *testing.T, id, start string, turn uint64) *runnerAction {
	t.Helper()
	return f.admit(t, &linkv1.Command{Id: id, Action: &linkv1.Command_CancelTurn{
		CancelTurn: &linkv1.CancelTurn{AgentId: runnerAgent, StartId: start, Turn: turn},
	}}, nil)
}

// wake lets every report that waits for space try again while the current block stays.
func (d *runnerLinkDouble) wake() {
	d.mu.Lock()
	defer d.mu.Unlock()
	close(d.space)
	d.space = make(chan struct{})
}

// waitTurn reads the current turn of one lead under the lifecycle lock until it is ready.
func (f *runnerFixture) waitTurn(t *testing.T, start string, number uint64, ready func(*runnerTurn) bool) {
	t.Helper()
	if !guardFixtureWait(f.ctx, func() bool {
		f.runner.mu.Lock()
		defer f.runner.mu.Unlock()
		l := f.runner.leads[start]
		return l != nil && l.turn != nil && l.turn.number == number && ready(l.turn)
	}) {
		t.Fatal("the exact turn did not reach the required lifecycle state")
	}
}

func (a *runnerAction) complete(t *testing.T) {
	t.Helper()
	select {
	case <-a.done:
		if a.err != nil || a.result == linkv1.CommandOutcome_COMMAND_OUTCOME_UNSPECIFIED {
			t.Fatal("the exact control did not resolve")
		}
	case <-a.ctx.Done():
		t.Fatal("the exact control did not return")
	}
}

func (f *runnerFixture) requireTerminalBefore(t *testing.T, action *runnerAction, turn uint64, outcome linkv1.TurnOutcome) {
	t.Helper()
	rows := f.reports.snapshot()
	if action.watermark == 0 || action.watermark > uint64(len(rows)) {
		t.Fatal("the cancel receipt did not cover a numbered terminal report")
	}
	row := rows[action.watermark-1].GetTurnEnded()
	if row.GetStartId() != runnerStart || row.GetRunId() != runnerRun ||
		row.GetTurn() != turn || row.GetOutcome() != outcome {
		t.Fatal("the cancel receipt did not cover its exact terminal report")
	}
}

func (f *runnerFixture) cancelEndsAfterExit(t *testing.T, id string, turn uint64, reason linkv1.AgentReportReason) {
	t.Helper()
	full := f.reports.block(func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
	cancel := f.cancel(t, id, runnerStart, turn)
	e := f.waitAttempt(t, full)
	f.requireTeardown(t, e, reason)
	cancel.pending(t)
	f.reports.unblock()
	cancel.require(t, runnerDone)
	f.ended(t, runnerAgent, runnerStart, runnerRun, reason)
}

func (f *runnerFixture) requireTeardown(t *testing.T, e *linkv1.Event, reason linkv1.AgentReportReason) {
	t.Helper()
	f.requireSafeRelease(t)
	f.gone(t, runnerStart)
	f.requireRefusal(t, runnerStart)
	f.requireHeld(t, runnerStart, runnerRun, false)
	if row := e.GetAgentEnded(); row.GetAgentId() != runnerAgent || row.GetStartId() != runnerStart ||
		row.GetRunId() != runnerRun || row.GetReason() != reason {
		t.Fatal("teardown tried to append the wrong cleanup evidence")
	}
	f.requireNoRelease(t, runnerStart)
}

func requireRunnerWithheld(t *testing.T, promptBytes, cancelWrites uint64) {
	t.Helper()
	if promptBytes != 0 || cancelWrites != 0 {
		t.Fatal("a withheld turn wrote prompt bytes or a cancel frame")
	}
}

func requireRunnerNoSuccessorCancel(t *testing.T, cancelWrites uint64) {
	t.Helper()
	if cancelWrites != 1 {
		t.Fatal("a stale cancellation or timer reached the successor turn")
	}
}

func requireRunnerCancelDrain(t *testing.T, rows []*linkv1.Event, input string, accepted uint64) {
	t.Helper()
	var joined strings.Builder
	offsets := make(map[string]uint32)
	ended := false
	for _, e := range rows {
		output := e.GetThreadOutput()
		if text := output.GetText(); text != nil {
			if ended || output.GetAgentId() != runnerAgent || output.GetStartId() != runnerStart ||
				output.GetRunId() != runnerRun || output.GetTurn() != 1 {
				t.Fatal("accepted text was numbered after cleanup or under the wrong producer")
			}
			item := output.GetItemId()
			if item == "" || text.GetPosition() != offsets[item] {
				t.Fatal("drained text did not continue at the numbered item's byte offset")
			}
			offsets[item] += uint32(len(text.GetText()))
			joined.WriteString(text.GetText())
		}
		if e.GetAgentEnded() != nil {
			ended = true
		}
	}
	if !ended || accepted == 0 || uint64(joined.Len()) != accepted || !strings.HasPrefix(input, joined.String()) {
		t.Fatal("the ignored cancellation did not drain the exact accepted output before cleanup")
	}
}

type runnerCancelClock struct {
	mu     sync.Mutex
	timers []*runnerCancelTimer
}

type runnerCancelTimer struct {
	duration time.Duration
	tick     chan time.Time
	stopped  atomic.Bool
}

func (c *runnerCancelClock) newTimer(duration time.Duration) (<-chan time.Time, func()) {
	timer := &runnerCancelTimer{duration: duration, tick: make(chan time.Time, 1)}
	c.mu.Lock()
	c.timers = append(c.timers, timer)
	c.mu.Unlock()
	return timer.tick, func() { timer.stopped.Store(true) }
}

func (c *runnerCancelClock) active(t *testing.T, ctx context.Context) *runnerCancelTimer {
	t.Helper()
	var active *runnerCancelTimer
	if !guardFixtureWait(ctx, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i := len(c.timers) - 1; i >= 0; i-- {
			if !c.timers[i].stopped.Load() {
				active = c.timers[i]
				return true
			}
		}
		return false
	}) {
		t.Fatal("the runner did not arm the cancellation deadline")
	}
	if active.duration != 10*time.Second {
		t.Fatal("the cancellation deadline was not ten wall-clock seconds")
	}
	return active
}

func (t *runnerCancelTimer) fire() { t.tick <- time.Unix(0, int64(t.duration)) }

// runnerWire observes only frame kinds and byte counts on the real guard input.
type runnerWire struct {
	io.WriteCloser
	promptBytes     atomic.Uint64
	cancelWrites    atomic.Uint64
	sessionWrites   atomic.Uint64
	partialBytes    atomic.Uint64
	breakNextPrompt atomic.Bool
	splitNextPrompt atomic.Bool
}

func (w *runnerWire) Write(p []byte) (int, error) {
	switch {
	case bytes.Contains(p, []byte(`"method":"session/new"`)):
		w.sessionWrites.Add(1)
	case bytes.Contains(p, []byte(`"method":"session/cancel"`)):
		w.cancelWrites.Add(1)
	case bytes.Contains(p, []byte(`"method":"session/prompt"`)):
		inject := w.breakNextPrompt.Swap(false)
		if (inject || w.splitNextPrompt.Swap(false)) && len(p) > 32 {
			n, err := w.WriteCloser.Write(p[:32])
			w.promptBytes.Add(uint64(n))
			w.partialBytes.Add(uint64(n))
			if err != nil {
				return n, err
			}
			if inject {
				return n, io.ErrShortWrite
			}
			m, err := w.WriteCloser.Write(p[n:])
			w.promptBytes.Add(uint64(m))
			return n + m, err
		}
		n, err := w.WriteCloser.Write(p)
		w.promptBytes.Add(uint64(n))
		return n, err
	}
	return w.WriteCloser.Write(p)
}

func (w *runnerWire) SetWriteDeadline(deadline time.Time) error {
	input, ok := w.WriteCloser.(*os.File)
	if !ok {
		return errors.New("the guard input is not a native pipe")
	}
	return input.SetWriteDeadline(deadline)
}
