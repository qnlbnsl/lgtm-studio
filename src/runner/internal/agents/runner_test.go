package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

const (
	runnerAgent = "fixture-lead"
	runnerStart = "fixture-start"
	runnerRun   = "fixture-producing-run"
	runnerGoal  = "Inspect the example.\nPreserve the exact input and café."
	runnerNext  = "Now check the example again."
	runnerDone  = linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
	runnerFail  = linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
	runnerOther = linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER
	runnerStop  = linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED
)

func TestSprint5FastStart(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	t.Run("immediate output and natural exit wait for start numbering", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 2)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).
			frame(runnerText("Immediate café.")).reply(acpFields{"stopReason": "end_turn"}).mark("replied"), false)
		before := f.gate("before-agent-started-buffered", runnerAgent, runnerStart, 0)
		after := f.gate("after-agent-started-buffered", runnerAgent, runnerStart, 1)
		start := f.start(t, runnerAgent, runnerStart, dir, nil)
		f.waitGate(t, before)
		full := f.reports.block(func(e *linkv1.Event) bool { return e.GetAgentStarted() != nil })
		f.marker(t, dir, "replied")
		f.gone(t, runnerStart)
		f.requireNoReports(t)
		start.pending(t)
		before.open()
		f.waitAttempt(t, full)
		f.requireNoReports(t)
		start.pending(t)
		f.reports.unblock()
		f.waitGate(t, after)
		rows := f.reports.snapshot()
		if len(rows) == 0 || rows[0].GetAgentStarted().GetSessionId() != acpFixtureSession {
			t.Fatal("the durable first report did not bind the scripted session")
		}
		start.pending(t)
		after.open()
		start.require(t, runnerDone)
		if start.watermark == 0 {
			t.Fatal("the completed start result covered no report")
		}
		f.waitReport(t, func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
		f.requireSafeRelease(t)
		requireRunnerFastOrder(t, f.reports.snapshot())
		requireRunnerStarted(t, f.reports.first(t), runnerAgent, runnerStart, runnerRun)
	})

	t.Run("start result precedes the held reply and a later prompt reuses the session", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 2)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("first-read").wait("first-reply").
			reply(acpFields{"stopReason": "end_turn"}).turn(runnerNext).mark("second-read").
			reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		start := f.start(t, runnerAgent, runnerStart, dir, nil)
		f.marker(t, dir, "first-read")
		start.require(t, runnerDone)
		requireRunnerStarted(t, f.reports.snapshot()[0], runnerAgent, runnerStart, runnerRun)
		busy := f.prompt(t, runnerStart, 2, "This input must be refused.")
		busy.require(t, runnerFail)
		f.release(t, dir, "first-reply")
		f.turnEnded(t, runnerStart, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		f.prompt(t, runnerStart, 3, runnerNext).require(t, runnerDone)
		f.marker(t, dir, "second-read")
		f.turnEnded(t, runnerStart, 3, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		if f.launches(runnerStart) != 1 || f.wire(t, runnerStart).sessionWrites.Load() != 1 {
			t.Fatal("the later prompt did not reuse one process and one session")
		}
	})

	// Post-build review of item 7, finding 1: with no output frame, only the terminal gate holds the report.
	t.Run("a first turn that ends without output waits for start numbering", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 2)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).
			reply(acpFields{"stopReason": "end_turn"}).mark("replied").wait("stay"), false)
		before := f.gate("before-agent-started-buffered", runnerAgent, runnerStart, 0)
		start := f.start(t, runnerAgent, runnerStart, dir, nil)
		f.waitGate(t, before)
		f.marker(t, dir, "replied")
		f.waitTerminalWatchers(t)
		f.requireNoReports(t)
		start.pending(t)
		before.open()
		start.require(t, runnerDone)
		f.turnEnded(t, runnerStart, 1, runnerFinished)
		rows := f.reports.snapshot()
		// The goal's receipt follows the numbered start (TestACPOpeningGoalReceipt).
		if len(rows) != 3 || rows[0].GetAgentStarted() == nil || rows[1].GetMessageDelivered().GetItem() != 1 ||
			rows[2].GetTurnEnded().GetTurn() != 1 {
			t.Fatal("the terminal report of an empty first turn overtook the numbered start")
		}
		requireRunnerStarted(t, rows[0], runnerAgent, runnerStart, runnerRun)
		if start.watermark == 0 {
			t.Fatal("the completed start result covered no report")
		}
	})
}

// waitTerminalWatchers waits until every terminal watcher of a turn has taken its reply.
// A watcher has then either parked on the start number or published its report and returned.
// No checkpoint lies between the reply and the terminal gate, so the scheduler state is the witness.
func (f *runnerFixture) waitTerminalWatchers(t *testing.T) {
	t.Helper()
	buf := make([]byte, 1<<20)
	if !guardFixtureWait(f.ctx, func() bool {
		n := runtime.Stack(buf, true)
		for n == len(buf) {
			buf = make([]byte, 2*len(buf))
			n = runtime.Stack(buf, true)
		}
		parked := 0
		for _, g := range strings.Split(string(buf[:n]), "\n\n") {
			if !strings.Contains(g, ".(*Runner).watchTurnLocked.func1(") {
				continue
			}
			header, _, _ := strings.Cut(g, "\n")
			if !strings.Contains(header, "[select") {
				return false
			}
			parked++
		}
		return parked > 0 || len(f.reports.snapshot()) > 0
	}) {
		t.Fatal("the terminal watcher did not take the reply of its turn")
	}
}

// TestSprint5StartProof covers decision 40: the runner holds AgentStarted until the
// start report proves the held folder and the clean set. A failed proof on the first
// turn is a start failure with its fixed reason. A failed proof on a later turn
// cancels the turn, ends the agent's process and reports AgentEnded with OTHER.
func TestSprint5StartProof(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	finished := linkv1.TurnOutcome_TURN_OUTCOME_FINISHED

	t.Run("agent started waits for the start report", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.scriptReported(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("goal-read").wait("report-release").
			mark("report-sent").startReport(acpFixtureSession, runnerCleanReport(dir)).
			frame(runnerText("Proved café.")).reply(acpFields{"stopReason": "end_turn"}).wait("stay"))
		before := f.gate("before-agent-started-buffered", runnerAgent, runnerStart, 0)
		start := f.start(t, runnerAgent, runnerStart, dir, nil)
		f.marker(t, dir, "goal-read")
		if runnerReachedWithin(before, time.Second) {
			t.Error("AgentStarted reached its append boundary before a start report proved the held folder")
		}
		start.pending(t)
		f.release(t, dir, "report-release")
		f.waitGate(t, before)
		if _, err := os.Stat(filepath.Join(dir, "report-sent")); err != nil {
			t.Error("AgentStarted was buffered before the agent sent its start report")
		}
		before.open()
		start.require(t, runnerDone)
		requireRunnerStarted(t, f.reports.first(t), runnerAgent, runnerStart, runnerRun)
		f.turnEnded(t, runnerStart, 1, finished)
		if runnerTurnText(f.reports.snapshot(), 1) != "Proved café." {
			t.Error("the proved first turn did not pass its output on")
		}
	})

	for _, tc := range []struct {
		name   string
		frames func(acpScript, string) acpScript
		reason linkv1.AgentReportReason
	}{
		{"absent report", func(s acpScript, _ string) acpScript {
			return s
		}, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED},
		{"report names another folder", func(s acpScript, other string) acpScript {
			return s.startReport(acpFixtureSession, runnerCleanReport(other)).frame(runnerText("Wrong folder."))
		}, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED},
		{"text before the report", func(s acpScript, other string) acpScript {
			return s.frame(runnerText("Too early.")).startReport(acpFixtureSession, runnerCleanReport(other))
		}, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED},
		{"report lists a tool server", func(s acpScript, _ string) acpScript {
			return s
		}, linkv1.AgentReportReason_AGENT_REPORT_REASON_START_REPORT_REFUSED},
	} {
		t.Run("first turn: "+tc.name+" is a start failure", func(t *testing.T) {
			t.Parallel()
			f := newRunnerFixture(t, build, 1)
			dir := f.repo(t, "lead")
			other := f.repo(t, "other")
			script := acpAutoScript().turn(runnerGoal)
			switch {
			case tc.reason == linkv1.AgentReportReason_AGENT_REPORT_REASON_START_REPORT_REFUSED:
				report := runnerCleanReport(dir)
				report.Servers = []acpFields{{"name": "user-tools", "status": "connected"}}
				script = script.startReport(acpFixtureSession, report).frame(runnerText("Unclean."))
			case tc.name == "text before the report":
				script = tc.frames(script, dir)
			default:
				script = tc.frames(script, other)
			}
			f.scriptReported(t, runnerStart, script.reply(acpFields{"stopReason": "end_turn"}).wait("stay"))
			start := f.start(t, runnerAgent, runnerStart, dir, nil)
			start.require(t, runnerFail)
			f.failedStart(t, runnerAgent, runnerStart, runnerRun, tc.reason)
			for _, row := range f.reports.snapshot() {
				if row.GetAgentStarted() != nil || row.GetThreadOutput() != nil || row.GetTurnEnded() != nil {
					t.Fatal("a start whose report did not prove a clean session in the held folder reported a start, output or a turn end")
				}
			}
			f.gone(t, runnerStart)
			f.requireRefusal(t, runnerStart)
			f.requireSafeRelease(t)
		})
	}

	t.Run("later turn: a failed proof cancels the turn and ends the agent with folder changed", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.scriptReported(t, runnerStart, acpAutoScript().turn(runnerGoal).
			startReport(acpFixtureSession, runnerCleanReport(dir)).frame(runnerText("First turn.")).
			reply(acpFields{"stopReason": "end_turn"}).
			turn(runnerNext).mark("second-read").frame(runnerText("Unproved later turn.")).wait("stay"))
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.turnEnded(t, runnerStart, 1, finished)
		f.prompt(t, runnerStart, 2, runnerNext).require(t, runnerDone)
		f.marker(t, dir, "second-read")
		f.waitReport(t, func(e *linkv1.Event) bool { return e.GetAgentEnded().GetStartId() == runnerStart })
		// Issue 1815: a later turn without its start report ends the agent with folder changed.
		f.ended(t, runnerAgent, runnerStart, runnerRun, reasonChanged)
		if f.wire(t, runnerStart).cancelWrites.Load() == 0 {
			t.Error("the runner did not cancel the later turn whose start report was absent")
		}
		f.gone(t, runnerStart)
		f.requireRefusal(t, runnerStart)
		f.requireSafeRelease(t)
		rows := f.reports.snapshot()
		if runnerTurnText(rows, 1) != "First turn." || runnerTurnText(rows, 2) != "" {
			t.Error("the later turn passed output on without a start report that proved the held folder")
		}
	})

	t.Run("a clean first turn starts and passes its output on", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		// The scripted agent sends the start report itself when session/new asks for it.
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).frame(runnerText("Clean café.")).
			reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		requireRunnerStarted(t, f.reports.first(t), runnerAgent, runnerStart, runnerRun)
		f.turnEnded(t, runnerStart, 1, finished)
		if runnerTurnText(f.reports.snapshot(), 1) != "Clean café." {
			t.Error("a clean first turn did not pass its output on")
		}
	})

	// Decision 42: an ending before the start report keeps its own cause. The
	// case "absent report" above still covers a normal end of turn with no
	// report, which stays folder changed.
	signedOut := linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT
	failed := linkv1.TurnOutcome_TURN_OUTCOME_FAILED
	exited := linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED
	endings := []struct {
		name   string
		frames func(acpScript) acpScript
		// first is the reason of the start failure on a first turn.
		first linkv1.AgentReportReason
		// outcome is the outcome of a later turn, or zero when the agent ends instead.
		outcome linkv1.TurnOutcome
	}{
		// The built code maps the error code -32000, Authentication required, to signed out.
		{"a signed-out reply", func(s acpScript) acpScript { return s.failure(-32000).wait("stay") },
			linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT, signedOut},
		// The built code maps every other error code to failed.
		{"another error reply", func(s acpScript) acpScript { return s.failure(-32603).wait("stay") },
			linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER, failed},
		// The scenario ends after the marker, so the scripted agent exits.
		{"an adapter exit", func(s acpScript) acpScript { return s }, exited, 0},
		{"the end of the adapter's output", func(s acpScript) acpScript { return s.closeOutput().wait("stay") }, exited, 0},
	}

	for _, tc := range endings {
		// The fixture's deadline of 18 seconds is far below the start deadline of
		// guardStartupLimit, so a start that waits for that deadline fails here.
		t.Run("first turn: "+tc.name+" before the report is a start failure with its own reason", func(t *testing.T) {
			t.Parallel()
			f := newRunnerFixture(t, build, 1)
			dir := f.repo(t, "lead")
			f.scriptReported(t, runnerStart, tc.frames(acpAutoScript().turn(runnerGoal).mark("goal-read")))
			start := f.start(t, runnerAgent, runnerStart, dir, nil)
			start.require(t, runnerFail)
			requireRunnerStartReason(t, f, runnerStart, tc.first)
			for _, row := range f.reports.snapshot() {
				if row.GetAgentStarted() != nil || row.GetThreadOutput() != nil || row.GetTurnEnded() != nil {
					t.Fatal("a start that ended before its start report reported a start, output or a turn end")
				}
			}
			f.gone(t, runnerStart)
			f.requireRefusal(t, runnerStart)
			f.requireSafeRelease(t)
		})
	}

	for _, tc := range endings {
		t.Run("later turn: "+tc.name+" before the report keeps its own cause", func(t *testing.T) {
			t.Parallel()
			f := newRunnerFixture(t, build, 1)
			dir := f.repo(t, "lead")
			f.scriptReported(t, runnerStart, tc.frames(acpAutoScript().turn(runnerGoal).
				startReport(acpFixtureSession, runnerCleanReport(dir)).frame(runnerText("First turn.")).
				reply(acpFields{"stopReason": "end_turn"}).
				turn(runnerNext).mark("second-read")))
			f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
			f.turnEnded(t, runnerStart, 1, finished)
			f.prompt(t, runnerStart, 2, runnerNext).require(t, runnerDone)
			f.marker(t, dir, "second-read")
			row := f.waitReport(t, func(e *linkv1.Event) bool {
				return e.GetTurnEnded().GetStartId() == runnerStart && e.GetTurnEnded().GetTurn() == 2 ||
					e.GetAgentEnded().GetStartId() == runnerStart
			})
			if tc.outcome != 0 {
				switch {
				case row.GetAgentEnded() != nil:
					t.Errorf("the agent ended with %s before its later turn ended with %s",
						row.GetAgentEnded().GetReason(), tc.outcome)
				case row.GetTurnEnded().GetOutcome() != tc.outcome:
					t.Errorf("the later turn ended with %s, want %s", row.GetTurnEnded().GetOutcome(), tc.outcome)
				}
			} else {
				ended := f.waitReport(t, func(e *linkv1.Event) bool { return e.GetAgentEnded().GetStartId() == runnerStart })
				if got := ended.GetAgentEnded().GetReason(); got != exited {
					t.Errorf("the agent ended with %s, want %s", got, exited)
				}
				f.gone(t, runnerStart)
				f.requireRefusal(t, runnerStart)
				f.requireSafeRelease(t)
			}
			rows := f.reports.snapshot()
			if runnerTurnText(rows, 1) != "First turn." || runnerTurnText(rows, 2) != "" {
				t.Error("the later turn that ended before its start report passed output on")
			}
		})
	}
}

// requireRunnerStartReason names the reasons, so a wrong reason is visible in
// the failure. A reason is a fixed value and holds no adapter data.
func requireRunnerStartReason(t *testing.T, f *runnerFixture, start string, want linkv1.AgentReportReason) {
	t.Helper()
	for _, e := range f.reports.snapshot() {
		if row := e.GetAgentStartFailed(); row.GetStartId() == start {
			if row.GetAgentId() != runnerAgent || row.GetRunId() != runnerRun {
				t.Error("the start failure did not carry the exact agent and run")
			}
			if row.GetReason() != want {
				t.Errorf("the start failed with %s, want %s", row.GetReason(), want)
			}
			return
		}
	}
	t.Error("the failed start completed before buffering its start failure")
}

// runnerCleanReport lists no plugin or skill, so it is clean for any built-in set.
func runnerCleanReport(cwd string) acpStartReport {
	report := acpCleanReport(cwd)
	report.Plugins, report.Skills = []acpFields{}, []string{}
	return report
}

func runnerReachedWithin(g *runnerGate, limit time.Duration) bool {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-g.reached:
		return true
	case <-timer.C:
		return false
	}
}

func runnerTurnText(rows []*linkv1.Event, turn uint64) string {
	var joined strings.Builder
	for _, row := range rows {
		if output := row.GetThreadOutput(); output.GetTurn() == turn && output.GetText() != nil {
			joined.WriteString(output.GetText().GetText())
		}
	}
	return joined.String()
}

// Serial: it reopens a runner and recovers it, and recovery must confirm that its process groups
// exited; a sibling test's fork can hold the group's lease past the recovery wait.
func TestSprint5StopBeforeSpawn(t *testing.T) {
	// Serial. The first case recovers a guard lease that a concurrent fork can retain after shutdown.
	build := buildACPFixture(t)
	t.Run("stop latches durably during preparation", func(t *testing.T) {
		f := newRunnerFixture(t, build, 2)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("forbidden-goal").wait("stay"), false)
		before := f.gate("before-guard-spawn", runnerAgent, runnerStart, 0)
		latch := f.gate("stop-latched", runnerAgent, runnerStart, 0)
		start := f.start(t, runnerAgent, runnerStart, dir, nil)
		f.waitGate(t, before)
		f.requireHeld(t, runnerStart, runnerRun, false)
		otherDir := f.repo(t, "separate")
		f.script(t, "separate-start", acpAutoScript().turn(runnerGoal).
			reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		f.start(t, "separate-lead", "separate-start", otherDir, nil).require(t, runnerDone)
		inventory := f.inventory(t)
		if len(inventory) != 2 || inventory[0].GetStartId() != runnerStart ||
			inventory[1].GetStartId() != "separate-start" || !inventory[1].GetProcessAlive() {
			t.Fatal("the inventory did not include preparation and a different live start in start order")
		}
		excessDir := f.repo(t, "excess")
		f.script(t, "excess-start", acpAutoScript().turn(runnerGoal).wait("stay"), false)
		f.start(t, "excess-lead", "excess-start", excessDir, nil).require(t, runnerFail)
		if f.launches("excess-start") != 0 {
			t.Fatal("the preparing start did not count against the configured limit")
		}
		stop := f.stop(t, runnerAgent, runnerStart)
		f.waitGate(t, latch)
		record := f.requireRefusal(t, runnerStart)
		if !record.noProcessIdentity() || f.launches(runnerStart) != 0 {
			t.Fatal("the refused start had already reached a guard launch")
		}
		f.requireNoRelease(t, runnerStart)
		stop.pending(t)
		latch.open()
		before.open()
		start.require(t, runnerFail)
		stop.require(t, runnerDone)
		f.ended(t, runnerAgent, runnerStart, runnerRun, runnerStop)
		f.noMarker(t, dir, "forbidden-goal")
		if f.launches(runnerStart) != 0 {
			t.Fatal("the stopped start reached guard launch after its barrier opened")
		}

		f.reopen(t)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerFail)
		if f.launches(runnerStart) != 0 {
			t.Fatal("a replacement runner launched a durably refused start")
		}
	})

	t.Run("startup failure waits for the living child and durable release", func(t *testing.T) {
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpScript{}.expect("initialize", nil).
			reply(acpFields{"protocolVersion": 99}).wait("stay"), true)
		before := f.gate("before-startup-teardown", runnerAgent, runnerStart, 0)
		release := f.gate("before-release-buffered", runnerAgent, runnerStart, 0)
		after := f.gate("after-release-buffered", runnerAgent, runnerStart, 1)
		start := f.start(t, runnerAgent, runnerStart, dir, nil)
		f.waitGate(t, before)
		f.liveChild(t, dir, runnerStart)
		f.requireHeld(t, runnerStart, runnerRun, true)
		f.requireNoReports(t)
		start.pending(t)
		f.git(t, dir, "commit", "--quiet", "--allow-empty", "-m", "Commit before startup teardown.")
		first := f.git(t, dir, "rev-parse", "HEAD")
		before.open()
		f.waitGate(t, release)
		f.gone(t, runnerStart)
		f.requireRefusal(t, runnerStart)
		f.requireHeld(t, runnerStart, runnerRun, false)
		f.requireNoReports(t)
		start.pending(t)
		release.open()
		f.waitGate(t, after)
		f.requireUnheld(t, runnerStart)
		start.pending(t)
		after.open()
		start.require(t, runnerFail)
		f.requireSafeRelease(t)
		row := f.failedStart(t, runnerAgent, runnerStart, runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED)
		if row.FirstCommit == nil || *row.FirstCommit != first {
			t.Fatal("startup failure did not seal its held checkout's first commit")
		}
	})

	t.Run("expiry has no side effect and its exact stop can confirm cleanup", func(t *testing.T) {
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().mark("unexpected-launch").wait("stay"), false)
		checks := atomic.Int32{}
		start := f.admit(t, runnerStartCommand(runnerAgent, runnerStart, dir, nil), func() bool {
			checks.Add(1)
			return false
		})
		start.require(t, linkv1.CommandOutcome_COMMAND_OUTCOME_EXPIRED)
		if checks.Load() == 0 || f.launches(runnerStart) != 0 {
			t.Fatal("an expired admission omitted the clock check or reached guard launch")
		}
		f.requireNoReports(t)
		f.requireUnheld(t, runnerStart)
		f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
		f.ended(t, runnerAgent, runnerStart, runnerRun, runnerStop)
		f.requireRefusal(t, runnerStart)
	})

	t.Run("a same-commit substitution before session setup receives no goal", func(t *testing.T) {
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.git(t, dir, "commit", "--quiet", "--allow-empty", "-m", "The reserved checkout's commit.")
		first := f.git(t, dir, "rev-parse", "HEAD")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("forbidden-goal").wait("stay"), false)
		guarded := f.gate("after-guard-spawn", runnerAgent, runnerStart, 0)
		start := f.start(t, runnerAgent, runnerStart, dir, &first)
		f.waitGate(t, guarded)
		if os.Rename(dir, dir+"-moved") != nil {
			t.Fatal("move the held checkout after launch")
		}
		f.git(t, f.root, "clone", "--quiet", "--local", "--no-hardlinks", dir+"-moved", dir)
		if f.git(t, dir, "rev-parse", "HEAD") != first {
			t.Fatal("the substituted checkout did not have the reserved commit")
		}
		guarded.open()
		start.require(t, runnerFail)
		f.failedStart(t, runnerAgent, runnerStart, runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
		f.requireSafeRelease(t)
		requireRunnerWithheld(t, f.wire(t, runnerStart).promptBytes.Load(), f.wire(t, runnerStart).cancelWrites.Load())
		f.noMarker(t, dir, "forbidden-goal")
		f.noMarker(t, dir+"-moved", "forbidden-goal")
	})
}

// Serial: it reopens a runner and recovers it, and recovery must confirm that its process groups
// exited; a sibling test's fork can hold the group's lease past the recovery wait.
func TestSprint5UnbornRelease(t *testing.T) {
	build := buildACPFixture(t)
	t.Run("commit is sealed and the checkout remains held until numbering", func(t *testing.T) {
		f := newRunnerFixture(t, build, 3)
		dir := f.repo(t, "unborn")
		f.running(t, dir)
		f.marker(t, dir, "first-read")
		f.git(t, dir, "commit", "--quiet", "--allow-empty", "-m", "The fixture's first commit.")
		commit := f.git(t, dir, "rev-parse", "HEAD")

		full := f.reports.block(func(e *linkv1.Event) bool { return e.GetAgentEnded().GetStartId() == runnerStart })
		stop := f.stop(t, runnerAgent, runnerStart)
		e := f.waitAttempt(t, full)
		f.requireSafeRelease(t)
		f.gone(t, runnerStart)
		f.requireRefusal(t, runnerStart)
		f.requireHeld(t, runnerStart, runnerRun, false)
		f.requireNoRelease(t, runnerStart)
		stop.pending(t)
		requireRunnerFirstCommit(t, e.GetAgentEnded(), &commit)

		appendErr := errors.New("the fixture rejected the release append")
		attempts := 0
		number, err := f.runner.CommitRelease(e, func() (uint64, error) {
			attempts++
			return 0, appendErr
		})
		if attempts != 1 || number != 0 || !errors.Is(err, appendErr) {
			t.Fatal("the release boundary did not return one refused append")
		}
		f.requireHeld(t, runnerStart, runnerRun, false)

		f.start(t, "competing-lead", "competing-start", dir, &commit).require(t, runnerFail)
		f.failedStart(t, "competing-lead", "competing-start", runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
		if f.launches("competing-start") != 0 {
			t.Fatal("a second agent launched before the first checkout release was numbered")
		}

		f.reports.unblock()
		stop.require(t, runnerDone)
		released := f.ended(t, runnerAgent, runnerStart, runnerRun, runnerStop)
		requireRunnerFirstCommit(t, released, &commit)
		f.requireUnheld(t, runnerStart)

		f.script(t, "next-start", acpAutoScript().turn(runnerGoal).mark("next-read").
			reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		f.start(t, "next-lead", "next-start", dir, released.FirstCommit).require(t, runnerDone)
		f.marker(t, dir, "next-read")
		f.stop(t, "next-lead", "wrong-start").require(t, runnerDone)
		f.ended(t, "next-lead", "wrong-start", runnerRun, runnerStop)
		f.requireLive(t, "next-start")
		f.stop(t, "next-lead", "next-start").require(t, runnerDone)
		requireRunnerFirstCommit(t, f.ended(t, "next-lead", "next-start", runnerRun, runnerStop), nil)

		f.reopen(t)
		previous := len(f.reports.snapshot())
		f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
		replayed := f.ended(t, runnerAgent, runnerStart, runnerRun, runnerStop)
		requireRunnerFirstCommit(t, replayed, &commit)
		if len(f.reports.snapshot()) != previous+1 || !proto.Equal(released, replayed) {
			t.Fatal("a fresh exact stop changed the earlier producer's cleanup evidence")
		}
		f.stop(t, "unknown-lead", "unknown-start").require(t, runnerDone)
		requireRunnerFirstCommit(t, f.ended(t, "unknown-lead", "unknown-start", f.opts.RunID, runnerStop), nil)
	})

	for _, name := range []string{"uncommitted", "missing path", "replaced path"} {
		t.Run(name, func(t *testing.T) {
			f := newRunnerFixture(t, build, 2)
			dir := f.repo(t, "unborn")
			f.running(t, dir)
			f.marker(t, dir, "first-read")
			if name != "uncommitted" {
				f.git(t, dir, "commit", "--quiet", "--allow-empty", "-m", "The original checkout's commit.")
				if os.Rename(dir, dir+"-moved") != nil {
					t.Fatal("move the original checkout out of its reserved path")
				}
			}
			if name == "replaced path" {
				f.repo(t, "unborn")
				f.git(t, dir, "commit", "--quiet", "--allow-empty", "-m", "The substitute checkout's commit.")
			}
			f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
			requireRunnerFirstCommit(t, f.ended(t, runnerAgent, runnerStart, runnerRun, runnerStop), nil)
		})
	}

	t.Run("shutdown with a full buffer preserves release evidence for recovery", func(t *testing.T) {
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.running(t, dir)
		f.liveChild(t, dir, runnerStart)
		f.git(t, dir, "commit", "--quiet", "--allow-empty", "-m", "The commit before shutdown.")
		first := f.git(t, dir, "rev-parse", "HEAD")
		full := f.reports.block(func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
		f.reopen(t)
		f.gone(t, runnerStart)
		f.requireRefusal(t, runnerStart)
		f.requireHeld(t, runnerStart, runnerRun, false)
		f.requireNoRelease(t, runnerStart)
		e := f.waitAttempt(t, full)
		requireRunnerFirstCommit(t, e.GetAgentEnded(), &first)
		f.reports.unblock()
		row := f.waitReport(t, func(e *linkv1.Event) bool {
			return e.GetAgentEnded().GetStartId() == runnerStart
		}).GetAgentEnded()
		requireRunnerFirstCommit(t, row, &first)
		if row.GetAgentId() != runnerAgent || row.GetRunId() != runnerRun {
			t.Fatal("recovery rebound the earlier producer's unnumbered release")
		}
		f.requireUnheld(t, runnerStart)
	})
}

func requireRunnerFastOrder(t *testing.T, rows []*linkv1.Event) {
	t.Helper()
	if len(rows) < 4 || rows[0].GetAgentStarted() == nil {
		t.Fatal("the immediate output or terminal report overtook the numbered start")
	}
	var text strings.Builder
	terminal := false
	for _, e := range rows[1:] {
		if row := e.GetThreadOutput(); row.GetText() != nil {
			if terminal || row.GetTurn() != 1 || row.GetAgentId() != runnerAgent ||
				row.GetStartId() != runnerStart || row.GetRunId() != runnerRun {
				t.Fatal("the immediate output was late or had the wrong producer")
			}
			text.WriteString(row.GetText().GetText())
		}
		if row := e.GetTurnEnded(); row != nil {
			if terminal || text.String() != "Immediate café." || row.GetTurn() != 1 ||
				row.GetOutcome() != runnerFinished || row.GetAgentId() != runnerAgent ||
				row.GetStartId() != runnerStart || row.GetRunId() != runnerRun {
				t.Fatal("the first turn did not finish after its complete answer")
			}
			terminal = true
		}
	}
	end := rows[len(rows)-1].GetAgentEnded()
	if !terminal || end.GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED ||
		end.GetAgentId() != runnerAgent || end.GetStartId() != runnerStart || end.GetRunId() != runnerRun {
		t.Fatal("the exact natural cleanup did not follow the finished turn")
	}
}

func requireRunnerStarted(t *testing.T, e *linkv1.Event, agent, start, run string) {
	t.Helper()
	row := e.GetAgentStarted()
	if row.GetAgentId() != agent || row.GetStartId() != start || row.GetRunId() != run ||
		row.GetSessionId() != acpFixtureSession || row.GetCheckedOutBranch() != "main" ||
		row.GetModeId() != "auto" || row.GetModelId() != "local" || row.GetEffortId() != "medium" {
		t.Fatal("the start report did not carry the requested identity and effective session choices")
	}
}

func requireRunnerFirstCommit(t *testing.T, row *linkv1.AgentEnded, want *string) {
	t.Helper()
	if row == nil || (want == nil && row.FirstCommit != nil) ||
		(want != nil && (row.FirstCommit == nil || *row.FirstCommit != *want)) {
		t.Fatal("the cleanup did not carry exactly the first commit proved at release")
	}
}

type runnerFixture struct {
	ctx         context.Context
	root        string
	build       acpFixtureBuild
	runner      *Runner
	opts        Options
	clock       runnerCancelClock
	accepted    atomic.Uint64
	commands    atomic.Uint64
	closeRunner func(context.Context) error

	mu      sync.Mutex
	launch  map[string]adapterLaunch
	guards  map[string][]runnerGuard
	gates   map[runnerCheckpointKey]*runnerGate
	reports *runnerLinkDouble
}

type runnerGuard struct {
	process *guardProcess
	wire    *runnerWire
	journal string
	group   int
}

// shortRunnerSocket keeps the fixture's sockets below the Unix socket path limit on macOS.
// The usage relay binds its own socket in the same private folder.
func shortRunnerSocket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(keeperSocketBase(), "lgtm-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, keeperToolsSocketName)
}

// newRunnerFixture opens a runner over a scratch state folder. Each configure function may change the options first.
func newRunnerFixture(t *testing.T, build acpFixtureBuild, limit int, configure ...func(*Options)) *runnerFixture {
	t.Helper()
	root := claimTestRoot(t)
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	t.Cleanup(cancel)
	f := &runnerFixture{
		ctx: ctx, root: root, build: build, launch: make(map[string]adapterLaunch),
		guards: make(map[string][]runnerGuard), gates: make(map[runnerCheckpointKey]*runnerGate),
		reports: &runnerLinkDouble{space: make(chan struct{})},
	}
	f.opts = Options{
		StateDir: root, Env: []string{"HOME=" + root, "XDG_CONFIG_HOME=" + root},
		Limit: limit, HelperExecutable: build.helper, RunID: runnerRun,
		Filter: outputFixtureOptions(&outputEventRecorder{}).Filter,
		Launch: func(_ context.Context, start string, _ *linkv1.StartAgent) (adapterLaunch, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			launch, ok := f.launch[start]
			if !ok {
				return adapterLaunch{}, errGuardAdapter
			}
			return launch, nil
		},
		StartGuard: f.startGuard, Emit: f.reports.emit, SpaceAvailable: f.reports.spaceAvailable,
		Checkpoint: f.checkpoint, NewCancelTimer: f.clock.newTimer,
	}
	for _, change := range configure {
		change(&f.opts)
	}
	f.reports.groupRelease = f.groupProvedAtAppend
	f.open(t)
	return f
}

func (f *runnerFixture) open(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r, err := New(ctx, f.opts)
	if err != nil || r == nil {
		cancel()
		t.Fatal("the runner could not open its scratch lifecycle state")
	}
	f.runner = r
	f.reports.lifecycle = r
	var once sync.Once
	var shutdownErr error
	shutdown := func(ctx context.Context) error {
		once.Do(func() {
			shutdownErr = r.Shutdown(ctx)
			cancel()
		})
		return shutdownErr
	}
	f.closeRunner = shutdown
	t.Cleanup(func() {
		ctx, done := context.WithTimeout(context.Background(), 8*time.Second)
		defer done()
		if shutdown(ctx) != nil {
			t.Error("the fixture runner did not shut down")
		}
		f.mu.Lock()
		var guards []runnerGuard
		for _, started := range f.guards {
			guards = append(guards, started...)
		}
		f.mu.Unlock()
		for _, guard := range guards {
			stopACPFixture(t, guard.process)
		}
	})
	if err := r.Recover(f.ctx); err != nil {
		t.Fatalf("the runner could not recover its scratch lifecycle state: %v", err)
	}
}

func (f *runnerFixture) reopen(t *testing.T) {
	t.Helper()
	if f.closeRunner(f.ctx) != nil {
		t.Fatal("the earlier runner did not finish shutdown")
	}
	f.opts.RunID = "fixture-replacement-run"
	f.open(t)
}

func (f *runnerFixture) startGuard(ctx context.Context, spec guardSpec) (*guardProcess, error) {
	record, err := readGuardJournal(spec.JournalPath)
	if err != nil || record.StartID == "" || record.AgentID == "" {
		return nil, errors.New("the runner did not persist the exact start before guard launch")
	}
	// This dependency always launches through the built guard and the fixture executable.
	if spec.Launch.Program != f.build.agent || spec.Helper != f.build.helper {
		return nil, errors.New("the fixture refused an unexpected executable")
	}
	p, err := startGuard(ctx, spec)
	if err != nil {
		return nil, err
	}
	guarded, err := readGuardJournal(spec.JournalPath)
	if err != nil || !guarded.hasProcessIdentity() {
		_ = p.Stop()
		_ = p.Input.Close()
		_ = p.Output.Close()
		_ = p.GroupGone(ctx)
		return nil, errors.New("the guard did not record its group before returning")
	}
	wire := &runnerWire{WriteCloser: p.Input}
	p.Input = wire
	f.mu.Lock()
	f.guards[record.StartID] = append(f.guards[record.StartID], runnerGuard{p, wire, spec.JournalPath, guarded.GroupID})
	f.mu.Unlock()
	return p, nil
}

func (f *runnerFixture) launches(start string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.guards[start])
}

func (f *runnerFixture) guard(t *testing.T, start string) runnerGuard {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	started := f.guards[start]
	if len(started) != 1 {
		t.Fatal("the exact start did not launch precisely one guarded process")
	}
	return started[0]
}

func (f *runnerFixture) wire(t *testing.T, start string) *runnerWire {
	t.Helper()
	return f.guard(t, start).wire
}

func (f *runnerFixture) gone(t *testing.T, start string) {
	t.Helper()
	requireRunnerGroupGone(t, f.guard(t, start).process.GroupGone(f.ctx) == nil)
}

func requireRunnerGroupGone(t *testing.T, proved bool) {
	t.Helper()
	if !proved {
		t.Fatal("the guard did not prove group exit at the required boundary")
	}
}

func (f *runnerFixture) requireLive(t *testing.T, start string) {
	t.Helper()
	live, err := guardGroupHasLiveMembers(f.guard(t, start).group)
	if err != nil || !live {
		t.Fatal("an exact stop for a different start affected the living group")
	}
}

func (f *runnerFixture) groupProvedAtAppend(start string) bool {
	f.mu.Lock()
	guards := f.guards[start]
	f.mu.Unlock()
	if len(guards) == 0 {
		return true
	}
	journal, err := readGuardJournal(guards[0].journal)
	if err != nil || !journal.GroupGone || (journal.Phase != guardRefused && journal.Phase != guardCleanupPending) {
		return false
	}
	live, err := guardGroupHasLiveMembers(guards[0].group)
	return err == nil && !live
}

func (f *runnerFixture) requireSafeRelease(t *testing.T) {
	t.Helper()
	requireRunnerSafeRelease(t, f.reports.earlyRelease.Load())
}

func requireRunnerSafeRelease(t *testing.T, early bool) {
	t.Helper()
	if early {
		t.Fatal("cleanup reached the append path before group exit and durable refusal")
	}
}

func (f *runnerFixture) liveChild(t *testing.T, dir, start string) {
	t.Helper()
	var child struct {
		PID  int `json:"pid"`
		PGID int `json:"pgid"`
	}
	if !guardFixtureWait(f.ctx, func() bool {
		data, err := os.ReadFile(filepath.Join(dir, "child-identity"))
		return err == nil && json.Unmarshal(data, &child) == nil && child.PID > 1
	}) {
		t.Fatal("the scripted child did not record its process identity")
	}
	record, err := readGuardJournal(f.guard(t, start).journal)
	info, probeErr := nativeGuardProcess(child.PID)
	if err != nil || probeErr != nil || child.PGID != record.GroupID || info.group != record.GroupID || info.exited {
		t.Fatal("the scripted child was not alive in the verified guard group")
	}
}

func (f *runnerFixture) requireRefusal(t *testing.T, start string) guardJournal {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(f.root, "runner"))
	if err == nil {
		for _, entry := range entries {
			if filepath.Ext(entry.Name()) != ".json" {
				continue
			}
			record, err := readGuardJournal(filepath.Join(f.root, "runner", entry.Name()))
			if err == nil && record.StartID == start && record.AgentID == runnerAgent && record.RunID == runnerRun {
				if (record.Phase == guardRefused || record.Phase == guardCleanupPending) &&
					(record.GroupGone || record.noProcessIdentity()) {
					return record
				}
			}
		}
	}
	t.Fatal("the exact start had no durable refusal and exit evidence")
	return guardJournal{}
}

func (f *runnerFixture) repo(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(f.root, name)
	if os.Mkdir(dir, 0o700) != nil {
		t.Fatal("create the fixture checkout directory")
	}
	f.git(t, dir, "init", "--quiet", "--template=", "--initial-branch=main")
	return dir
}

func (f *runnerFixture) git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(f.ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"HOME=" + f.root, "XDG_CONFIG_HOME=" + f.root, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_SYSTEM=" + os.DevNull,
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the local fixture Git command failed (%T)", err)
	}
	return strings.TrimSpace(string(out))
}

func (f *runnerFixture) script(t *testing.T, start string, steps acpScript, child bool) {
	t.Helper()
	launch := f.build.launch(t, f.root, start+".json", "fixture", steps)
	if child {
		var scenario struct {
			Steps []json.RawMessage `json:"steps"`
		}
		path := launch.Args[0]
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &scenario) != nil {
			t.Fatal("read the scripted child scenario")
		}
		scenario.Steps = append([]json.RawMessage{json.RawMessage(`{"spawn_child":"child-identity"}`)}, scenario.Steps...)
		data, err = json.Marshal(scenario)
		if err != nil || os.WriteFile(path, data, 0o600) != nil {
			t.Fatal("write the scripted child scenario")
		}
	}
	f.mu.Lock()
	f.launch[start] = launch
	f.mu.Unlock()
}

// scriptReported writes a scenario that sends its own start reports, so the
// scripted agent sends none of its own.
func (f *runnerFixture) scriptReported(t *testing.T, start string, steps acpScript) {
	t.Helper()
	f.script(t, start, steps, false)
	f.mu.Lock()
	path := f.launch[start].Args[0]
	f.mu.Unlock()
	data, err := json.Marshal(struct {
		Manual bool      `json:"manual_start_reports"`
		Steps  acpScript `json:"steps"`
	}{true, steps})
	if err != nil || os.WriteFile(path, data, 0o600) != nil {
		t.Fatal("write the scenario that sends its own start reports")
	}
}

// runnerText writes the members of a text update in the order of the streaming profile.
// A map would be encoded with its keys sorted, which puts the content ahead of the update kind.
func runnerText(text string) acpFields {
	body, err := json.Marshal(text)
	if err != nil {
		panic(err)
	}
	return acpFields{"method": "session/update", "params": json.RawMessage(
		`{"sessionId":"` + acpFixtureSession + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":` + string(body) + `}}}`)}
}

func (f *runnerFixture) marker(t *testing.T, dir, marker string) {
	t.Helper()
	if !guardFixtureWait(f.ctx, func() bool {
		_, err := os.Stat(filepath.Join(dir, marker))
		return err == nil
	}) {
		t.Fatal("the scripted agent did not reach its expected step")
	}
}

func (f *runnerFixture) noMarker(t *testing.T, dir, marker string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, marker)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the scripted agent reached a forbidden observation")
	}
}

func (f *runnerFixture) release(t *testing.T, dir, marker string) {
	t.Helper()
	if os.WriteFile(filepath.Join(dir, marker), nil, 0o600) != nil {
		t.Fatal("release the scripted agent's observation")
	}
}

func (f *runnerFixture) running(t *testing.T, dir string) {
	t.Helper()
	f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("first-read").
		reply(acpFields{"stopReason": "end_turn"}).wait("stay"), true)
	f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
	f.turnEnded(t, runnerStart, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
}

type runnerAction struct {
	ctx       context.Context
	done      chan struct{}
	result    linkv1.CommandOutcome
	err       error
	watermark uint64
	refused   bool
}

func (a *runnerAction) require(t *testing.T, want linkv1.CommandOutcome) {
	t.Helper()
	select {
	case <-a.done:
		if a.err != nil || a.result != want {
			t.Fatalf("the command outcome was %s, want %s (error type %T)", a.result, want, a.err)
		}
	case <-a.ctx.Done():
		t.Fatalf("the command did not complete with %s at the required boundary", want)
	}
}

func (a *runnerAction) pending(t *testing.T) {
	t.Helper()
	select {
	case <-a.done:
		t.Fatal("a command completed before its required evidence")
	default:
	}
}

func (f *runnerFixture) admit(t *testing.T, cmd *linkv1.Command, canStart func() bool) *runnerAction {
	t.Helper()
	if canStart == nil {
		canStart = func() bool { return true }
	}
	fixtureFolderTarget(t, cmd)
	return f.reports.dispatch(t, f.ctx, f.runner, cmd, canStart)
}

// fixtureFolderTarget names the folder of a fixture start that a test leaves unnamed (issue 1718).
// A start in the fixture's own folder runs there as in a worktree that the client made. A start
// that makes a worktree from the folder needs the folder attached, so the start names it by its
// first commit (issue 2033). A test of the target names one itself, and an empty target is refused
// as an unset one.
func fixtureFolderTarget(t *testing.T, cmd *linkv1.Command) {
	t.Helper()
	start := cmd.GetStartAgent()
	if start == nil {
		return
	}
	unnamed := start.FolderTarget == nil || start.FolderTarget.GetKind() == linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE
	switch {
	case start.WorktreeBranch != nil && unnamed:
		start.FolderTarget = attachedTarget(rootCommitForTest(t, start.GetResolvedPath()))
	case start.FolderTarget == nil:
		start.FolderTarget = &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}
	}
}

func (f *runnerFixture) start(t *testing.T, agent, start, dir string, firstCommit *string) *runnerAction {
	t.Helper()
	return f.admit(t, runnerStartCommand(agent, start, dir, firstCommit), nil)
}

func runnerStartCommand(agent, start, dir string, firstCommit *string) *linkv1.Command {
	return &linkv1.Command{Id: start, Action: &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
		AgentId: agent, Harness: "claude", ResolvedPath: dir, FirstCommit: firstCommit,
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, Goal: runnerGoal,
		// The fixture's folder is not attached, so a start runs there as in a client's worktree.
		FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE},
	}}}
}

func (f *runnerFixture) prompt(t *testing.T, start string, turn uint64, text string) *runnerAction {
	t.Helper()
	return f.admit(t, &linkv1.Command{Id: fmt.Sprintf("prompt-%d", turn), Action: &linkv1.Command_Prompt{
		Prompt: &linkv1.Prompt{AgentId: runnerAgent, StartId: start, Turn: turn, Text: text},
	}}, nil)
}

func (f *runnerFixture) stop(t *testing.T, agent, start string) *runnerAction {
	t.Helper()
	return f.admit(t, &linkv1.Command{Id: fmt.Sprintf("stop-%d", f.commands.Add(1)), Action: &linkv1.Command_StopAgent{
		StopAgent: &linkv1.StopAgent{AgentId: agent, StartId: start},
	}}, nil)
}

type runnerCheckpointKey struct {
	name, agent, start string
	number             uint64
}

type runnerGate struct {
	reached chan struct{}
	resume  chan struct{}
	signal  sync.Once
	release sync.Once
}

func (g *runnerGate) open() { g.release.Do(func() { close(g.resume) }) }

func (f *runnerFixture) gate(name, agent, start string, number uint64) *runnerGate {
	g := &runnerGate{reached: make(chan struct{}), resume: make(chan struct{})}
	f.mu.Lock()
	f.gates[runnerCheckpointKey{name, agent, start, number}] = g
	f.mu.Unlock()
	return g
}

func (f *runnerFixture) checkpoint(ctx context.Context, name, agent, start string, number uint64) error {
	if name == "output-accepted" && agent == runnerAgent && start == runnerStart {
		f.accepted.Store(number)
	}
	f.mu.Lock()
	g := f.gates[runnerCheckpointKey{name, agent, start, number}]
	f.mu.Unlock()
	if g == nil {
		return nil
	}
	g.signal.Do(func() { close(g.reached) })
	select {
	case <-g.resume:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-f.ctx.Done():
		return f.ctx.Err()
	}
}

func (f *runnerFixture) waitGate(t *testing.T, g *runnerGate) {
	t.Helper()
	select {
	case <-g.reached:
	case <-f.ctx.Done():
		t.Fatal("the runner did not reach the exact lifecycle checkpoint")
	}
}

// runnerLinkDouble replaces item 8 dispatch and storage and item 9 release wiring.
type runnerLinkDouble struct {
	lifecycle    *Runner
	mu           sync.Mutex
	space        chan struct{}
	rows         []*linkv1.Event
	blocked      func(*linkv1.Event) bool
	attempt      chan *linkv1.Event
	groupRelease func(string) bool
	earlyRelease atomic.Bool
}

func (d *runnerLinkDouble) dispatch(t *testing.T, ctx context.Context, r *Runner, cmd *linkv1.Command, canStart func() bool) *runnerAction {
	t.Helper()
	execute, err := r.Admit(cmd, canStart)
	if err != nil || execute == nil {
		t.Fatalf("the lifecycle did not admit the command to its execution lane (%T)", cmd.Action)
	}
	a := &runnerAction{ctx: ctx, done: make(chan struct{})}
	go func() {
		defer close(a.done)
		a.result, a.err = execute(ctx)
		start := cmd.GetCancelTurn().GetStartId()
		if a.result == runnerInterrupted && cmd.GetStartAgent() != nil {
			start = cmd.GetId()
		}
		if start != "" {
			a.refused = d.groupRelease(start)
		}
		d.mu.Lock()
		a.watermark = uint64(len(d.rows))
		d.mu.Unlock()
	}()
	return a
}

func (d *runnerLinkDouble) emit(_ context.Context, e *linkv1.Event) (uint64, error) {
	appendEvent := func() (uint64, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.blocked != nil && d.blocked(e) {
			select {
			case d.attempt <- proto.CloneOf(e):
			default:
			}
			return 0, nil
		}
		numbered := proto.CloneOf(e)
		numbered.Number = uint64(len(d.rows) + 1)
		d.rows = append(d.rows, numbered)
		return numbered.Number, nil
	}
	start := e.GetAgentStartFailed().GetStartId()
	if start == "" {
		start = e.GetAgentEnded().GetStartId()
	}
	if start != "" {
		if !d.groupRelease(start) {
			d.earlyRelease.Store(true)
		}
		return d.lifecycle.CommitRelease(e, appendEvent)
	}
	return appendEvent()
}

func (d *runnerLinkDouble) snapshot() []*linkv1.Event {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]*linkv1.Event(nil), d.rows...)
}

func (d *runnerLinkDouble) first(t *testing.T) *linkv1.Event {
	t.Helper()
	rows := d.snapshot()
	if len(rows) == 0 {
		t.Fatal("the start result arrived before any report was numbered")
	}
	return rows[0]
}

func (d *runnerLinkDouble) spaceAvailable() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.space
}

func (d *runnerLinkDouble) block(match func(*linkv1.Event) bool) <-chan *linkv1.Event {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.blocked = match
	d.attempt = make(chan *linkv1.Event, 1)
	return d.attempt
}

func (d *runnerLinkDouble) unblock() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.blocked = nil
	close(d.space)
	d.space = make(chan struct{})
}

func (f *runnerFixture) waitAttempt(t *testing.T, attempt <-chan *linkv1.Event) *linkv1.Event {
	t.Helper()
	select {
	case row := <-attempt:
		return row
	case <-f.ctx.Done():
		t.Fatal("the emitter did not try the blocked report")
		return nil
	}
}

func (f *runnerFixture) waitReport(t *testing.T, match func(*linkv1.Event) bool) *linkv1.Event {
	t.Helper()
	var found *linkv1.Event
	if !guardFixtureWait(f.ctx, func() bool {
		for _, row := range f.reports.snapshot() {
			if match(row) {
				found = row
				return true
			}
		}
		return false
	}) {
		t.Fatal("the required report did not reach the append boundary")
	}
	return found
}

func (f *runnerFixture) turnEnded(t *testing.T, start string, turn uint64, want linkv1.TurnOutcome) *linkv1.TurnEnded {
	t.Helper()
	row := f.waitReport(t, func(e *linkv1.Event) bool {
		return e.GetTurnEnded().GetStartId() == start && e.GetTurnEnded().GetTurn() == turn
	}).GetTurnEnded()
	if row.GetOutcome() != want || row.GetAgentId() != runnerAgent || row.GetRunId() != runnerRun {
		t.Fatal("the terminal report did not match the exact turn, producer and outcome")
	}
	return row
}

func (f *runnerFixture) ended(t *testing.T, agent, start, run string, reason linkv1.AgentReportReason) *linkv1.AgentEnded {
	t.Helper()
	rows := f.reports.snapshot()
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i].GetAgentEnded()
		if row.GetStartId() == start {
			if row.GetAgentId() != agent || row.GetRunId() != run || row.GetReason() != reason {
				t.Fatal("the cleanup had the wrong agent, producing run or reason")
			}
			return row
		}
	}
	t.Fatal("the command returned before buffering its matching cleanup")
	return nil
}

func (f *runnerFixture) failedStart(t *testing.T, agent, start, run string, reason linkv1.AgentReportReason) *linkv1.AgentStartFailed {
	t.Helper()
	for _, e := range f.reports.snapshot() {
		row := e.GetAgentStartFailed()
		if row.GetStartId() == start {
			if row.GetAgentId() != agent || row.GetRunId() != run || row.GetReason() == 0 ||
				(reason != 0 && row.GetReason() != reason) {
				t.Fatal("the startup failure did not carry the exact start and reason")
			}
			return row
		}
	}
	t.Fatal("the failed start completed before buffering its matching failure")
	return nil
}

func (f *runnerFixture) requireNoReports(t *testing.T) {
	t.Helper()
	if len(f.reports.snapshot()) != 0 {
		t.Fatal("a report was numbered before the required lifecycle evidence")
	}
}

func (f *runnerFixture) requireNoRelease(t *testing.T, start string) {
	t.Helper()
	for _, row := range f.reports.snapshot() {
		if row.GetAgentEnded().GetStartId() == start || row.GetAgentStartFailed().GetStartId() == start {
			t.Fatal("cleanup was numbered before the required lifecycle evidence")
		}
	}
}

func (f *runnerFixture) inventory(t *testing.T) []*linkv1.HeldAgentStart {
	t.Helper()
	var rows []*linkv1.HeldAgentStart
	calls := 0
	err := f.runner.WithInventory(func(snapshot *linkv1.AgentStarts) error {
		if snapshot == nil {
			return errors.New("the inventory callback received no report")
		}
		calls++
		rows = proto.CloneOf(snapshot).GetStarts()
		return nil
	})
	if err != nil || calls != 1 {
		t.Fatal("the lifecycle did not supply one inventory under its append boundary")
	}
	return rows
}

func (f *runnerFixture) requireHeld(t *testing.T, start, run string, live bool) {
	t.Helper()
	for _, row := range f.inventory(t) {
		if row.GetStartId() == start && row.GetAgentId() == runnerAgent &&
			row.GetRunId() == run && row.GetProcessAlive() == live {
			return
		}
	}
	t.Fatal("the inventory lost the held start, its producer or group liveness")
}

func (f *runnerFixture) requireUnheld(t *testing.T, start string) {
	t.Helper()
	for _, row := range f.inventory(t) {
		if row.GetStartId() == start {
			t.Fatal("numbered cleanup did not retire the checkout claim")
		}
	}
}

func TestAgentCapacityAbove64(t *testing.T) {
	t.Parallel()
	opts := Options{
		RunID: runnerRun, StateDir: t.TempDir(), Limit: 126,
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	}
	r, err := New(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer r.stop()
	if got := r.startLimit(); got != 126 {
		t.Fatalf("start limit = %d, want 126", got)
	}
}
