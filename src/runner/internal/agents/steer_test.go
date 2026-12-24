package agents

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	deliverySteered   = linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED
	deliveryBeganTurn = linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN
	deliveryWithheld  = linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD
	// steerPromptID is the request number of the first prompt: initialize, session/new and the
	// mode come before it.
	steerPromptID = 4
)

// TestSprint6InitializeCapabilities covers item C6-1: the runner reads steering, resume and load
// from the adapter's answer to initialize, in the shape that the pinned adapter 0.113.0 sends.
func TestSprint6InitializeCapabilities(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	for _, tc := range []struct {
		name string
		meta acpFields
		caps acpFields
		want acpCapabilities
	}{
		{"the pinned adapter's answer", acpFields{"steering": acpFields{"supported": true}},
			acpFields{"loadSession": true, "sessionCapabilities": acpFields{"resume": acpFields{}, "list": acpFields{}}},
			acpCapabilities{Steering: true, Resume: true, Load: true}},
		{"an answer that offers none", acpFields{}, acpFields{}, acpCapabilities{}},
		{"steering not supported and resume null", acpFields{"steering": acpFields{"supported": false}},
			acpFields{"loadSession": false, "sessionCapabilities": acpFields{"resume": nil}}, acpCapabilities{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := build.start(t, acpScript{}.expect("initialize", nil).reply(acpFields{
				"protocolVersion": 1, "agentInfo": acpFields{"name": "scripted-agent", "version": "fixture"},
				"agentCapabilities": tc.caps, "_meta": tc.meta,
			}).expect("session/new", nil).reply(acpFields{"sessionId": acpFixtureSession}))
			session, err := openSession(f.ctx, f.guard, f.dir)
			requireACPSession(t, session, err)
			if session.capabilities != tc.want {
				t.Fatalf("the session read %+v from initialize, want %+v", session.capabilities, tc.want)
			}
		})
	}
}

// TestSprint6Steering covers item C6-1: a message to a working agent steers its running turn, begins
// the next turn, or is withheld, and the reports keep the order that the server relies on.
func TestSprint6Steering(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)

	t.Run("a message enters the running turn", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpSteeringScript().turn(runnerGoal).mark("first-read").
			steering("Turn left.").reply(acpFields{"outcome": "injected"}).
			text("Steered answer.").promptReply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.marker(t, dir, "first-read")
		report := f.reports.block(steerDelivered(2, deliverySteered))
		steer := f.steer(t, 1, 2, "Turn left.")
		f.waitAttempt(t, report)
		// The adapter has answered the prompt, and the turn's end waits for the steered report.
		f.waitTurn(t, runnerStart, 1, func(turn *runnerTurn) bool { return turn.replied })
		if steerCount(f.reports.snapshot(), steerEnded(1)) != 0 {
			t.Fatal("the turn ended before the report of the message steered into it")
		}
		f.reports.unblock()
		steer.require(t, runnerDone)
		f.turnEnded(t, runnerStart, 1, runnerFinished)
		rows := f.reports.snapshot()
		requireSteerOrder(t, rows, steerDelivered(2, deliverySteered), steerEnded(1))
		if steerCount(rows, steerEnded(2)) != 0 || steerCount(rows, steerIsDelivered) != 1 {
			t.Fatal("a steered message began a turn of its own")
		}
		if steerCount(rows, steerDelivered(1, deliveryBeganTurn)) != 1 {
			t.Fatal("the goal that began the first turn was not reported once as begun")
		}
		if runnerTurnText(rows, 1) != "Steered answer." {
			t.Fatal("the steered turn did not pass its output on")
		}
	})

	t.Run("a message sent as the turn ends begins the next turn", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpSteeringScript().turn(runnerGoal).mark("first-read").
			steering("Late message.").reply(acpFields{"outcome": "promptRequired", "reason": "noRunningTurn"}).
			promptReply(acpFields{"stopReason": "end_turn"}).
			turn("Late message.").text("Late answer.").reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.marker(t, dir, "first-read")
		baseline := f.wire(t, runnerStart).promptBytes.Load()
		report := f.reports.block(steerDelivered(2, deliveryBeganTurn))
		late := f.steer(t, 1, 2, "Late message.")
		f.waitAttempt(t, report)
		// Review of the sprint 6 integration, finding 1: a message began a turn only once it was
		// written, and the new turn's output still waits for that report.
		if f.wire(t, runnerStart).promptBytes.Load() == baseline {
			t.Fatal("the runner reported that the message began a turn before it wrote the message")
		}
		late.pending(t)
		if steerCount(f.reports.snapshot(), steerOutput(2)) != 0 {
			t.Fatal("the new turn's output was numbered before the report that its message began it")
		}
		f.reports.unblock()
		late.require(t, runnerDone)
		f.turnEnded(t, runnerStart, 2, runnerFinished)
		rows := f.reports.snapshot()
		requireSteerOrder(t, rows, steerEnded(1), steerDelivered(2, deliveryBeganTurn), steerOutput(2), steerEnded(2))
		if runnerTurnText(rows, 2) != "Late answer." || steerCount(rows, steerIsDelivered) != 1 {
			t.Fatal("the late message was not answered once in its own turn")
		}
	})

	t.Run("a harness without steering holds messages until the turn ends", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("first-read").wait("first-reply").
			reply(acpFields{"stopReason": "end_turn"}).
			turn("Held one.").mark("one-read").reply(acpFields{"stopReason": "end_turn"}).
			turn("Held two.").reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.marker(t, dir, "first-read")
		one := f.steer(t, 1, 2, "Held one.")
		two := f.steer(t, 1, 3, "Held two.")
		one.pending(t)
		two.pending(t)
		f.noMarker(t, dir, "one-read")
		f.release(t, dir, "first-reply")
		one.require(t, runnerDone)
		two.require(t, runnerDone)
		f.turnEnded(t, runnerStart, 3, runnerFinished)
		requireSteerOrder(t, f.reports.snapshot(),
			steerEnded(1), steerDelivered(2, deliveryBeganTurn), steerEnded(2), steerDelivered(3, deliveryBeganTurn), steerEnded(3))
	})

	t.Run("a cancelled turn keeps the message that waits for its end", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("first-read").
			expect("session/cancel", runnerCancelParams()).reply(acpFields{"stopReason": "cancelled"}).
			turn("Held.").reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.marker(t, dir, "first-read")
		held := f.steer(t, 1, 2, "Held.")
		f.cancel(t, "cancel-running", runnerStart, 1).require(t, runnerDone)
		held.require(t, runnerDone)
		f.turnEnded(t, runnerStart, 2, runnerFinished)
		requireSteerOrder(t, f.reports.snapshot(), steerEndedWith(1, runnerCancelled), steerDelivered(2, deliveryBeganTurn), steerEnded(2))
	})

	t.Run("an agent that ends withholds a waiting message", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("first-read").wait("stay").
			turn("Never written.").mark("forbidden-read"), false)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.marker(t, dir, "first-read")
		held := f.steer(t, 1, 2, "Never written.")
		held.pending(t)
		f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
		held.require(t, runnerDone)
		f.ended(t, runnerAgent, runnerStart, runnerRun, runnerStop)
		rows := f.reports.snapshot()
		if steerCount(rows, steerDelivered(2, deliveryWithheld)) != 1 || steerCount(rows, steerEnded(2)) != 0 {
			t.Fatal("the message of an ended agent was not reported as withheld")
		}
		f.noMarker(t, dir, "forbidden-read")
	})

	// Review of the sprint 6 integration, finding 1: a stop between the end of the running turn and
	// the write of a waiting message withholds the message, and it never began a turn.
	t.Run("a stop before the write withholds a message that would begin a turn", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("first-read").wait("first-reply").
			reply(acpFields{"stopReason": "end_turn"}).
			turn("Never written.").mark("forbidden-read").wait("stay"), false)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.marker(t, dir, "first-read")
		baseline := f.wire(t, runnerStart).promptBytes.Load()
		gate := f.gate("before-prompt-write", runnerAgent, runnerStart, 2)
		held := f.steer(t, 1, 2, "Never written.")
		f.release(t, dir, "first-reply")
		f.waitGate(t, gate)
		f.stop(t, runnerAgent, runnerStart).require(t, runnerDone)
		gate.open()
		held.require(t, runnerDone)
		f.ended(t, runnerAgent, runnerStart, runnerRun, runnerStop)
		rows := f.reports.snapshot()
		if steerCount(rows, steerDelivered(2, deliveryWithheld)) != 1 || steerCount(rows, steerDelivered(2, deliveryBeganTurn)) != 0 {
			t.Fatal("a message that the stop kept from the agent was not reported as withheld alone")
		}
		if f.wire(t, runnerStart).promptBytes.Load() != baseline {
			t.Fatal("the runner wrote a message after the agent was stopped")
		}
		f.noMarker(t, dir, "forbidden-read")
	})

	// Review of the sprint 6 integration, finding 1: a Steer that expires while its message waits for
	// the running turn writes nothing and reports nothing, and the server's note stands.
	t.Run("an expired message is not written after the running turn", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).mark("first-read").wait("first-reply").
			reply(acpFields{"stopReason": "end_turn"}).
			turn(runnerNext).mark("next-read").reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.marker(t, dir, "first-read")
		baseline := f.wire(t, runnerStart).promptBytes.Load()
		// The first check of the deadline passes, while the message waits for the running turn.
		// Every later check finds the Steer expired.
		var checks atomic.Int32
		admitted := make(chan struct{})
		held := f.admit(t, &linkv1.Command{Id: "steer-2", Action: &linkv1.Command_Steer{
			Steer: &linkv1.Steer{AgentId: runnerAgent, StartId: runnerStart, Turn: 1, Item: 2, Text: "Too late."},
		}}, func() bool {
			if checks.Add(1) == 1 {
				close(admitted)
				return true
			}
			return false
		})
		select {
		case <-admitted:
		case <-f.ctx.Done():
			t.Fatal("the Steer never checked its deadline")
		}
		held.pending(t)
		f.release(t, dir, "first-reply")
		held.require(t, linkv1.CommandOutcome_COMMAND_OUTCOME_EXPIRED)
		f.turnEnded(t, runnerStart, 1, runnerFinished)
		if steerCount(f.reports.snapshot(), steerIsDelivered) != 0 {
			t.Fatal("an expired message was reported as delivered or withheld")
		}
		if f.wire(t, runnerStart).promptBytes.Load() != baseline {
			t.Fatal("the runner wrote a message whose Steer had expired")
		}
		// The lead stays usable: the next turn runs.
		f.prompt(t, runnerStart, 3, runnerNext).require(t, runnerDone)
		f.marker(t, dir, "next-read")
		f.turnEnded(t, runnerStart, 3, runnerFinished)
	})
}

// TestSprint6LaterTurnEndReasons covers issue 1815: an agent that ends in a later turn because its
// folder or its clean set changed names that reason.
func TestSprint6LaterTurnEndReasons(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)

	t.Run("a checkout replaced before a later turn ends the agent with folder changed", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).reply(acpFields{"stopReason": "end_turn"}).
			turn(runnerNext).mark("forbidden-read").wait("stay"), false)
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.turnEnded(t, runnerStart, 1, runnerFinished)
		baseline := f.wire(t, runnerStart).promptBytes.Load()
		if os.Rename(dir, filepath.Join(f.root, "moved")) != nil || os.Mkdir(dir, 0o700) != nil {
			t.Fatal("could not replace the held checkout")
		}
		f.prompt(t, runnerStart, 2, runnerNext).require(t, runnerFail)
		f.ended(t, runnerAgent, runnerStart, runnerRun, reasonChanged)
		if f.wire(t, runnerStart).promptBytes.Load() != baseline {
			t.Fatal("the runner wrote a prompt into a replaced checkout")
		}
	})

	t.Run("a later turn whose report lists a tool server ends the agent with a refused report", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		unclean := runnerCleanReport(dir)
		unclean.Servers = []acpFields{{"name": "user-tools", "status": "connected"}}
		f.scriptReported(t, runnerStart, acpAutoScript().turn(runnerGoal).
			startReport(acpFixtureSession, runnerCleanReport(dir)).text("First turn.").
			reply(acpFields{"stopReason": "end_turn"}).
			turn(runnerNext).startReport(acpFixtureSession, unclean).text("Unclean.").wait("stay"))
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.turnEnded(t, runnerStart, 1, runnerFinished)
		f.prompt(t, runnerStart, 2, runnerNext).require(t, runnerDone)
		f.waitReport(t, func(e *linkv1.Event) bool { return e.GetAgentEnded().GetStartId() == runnerStart })
		f.ended(t, runnerAgent, runnerStart, runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_START_REPORT_REFUSED)
		if runnerTurnText(f.reports.snapshot(), 2) != "" {
			t.Fatal("the unclean later turn passed output on")
		}
	})
}

// acpSteeringScript opens a session whose adapter advertises steering, as the pinned adapter does.
func acpSteeringScript() acpScript {
	return acpScript{}.expect("initialize", nil).reply(acpFields{
		"protocolVersion": 1, "agentInfo": acpFields{"name": "scripted-agent", "version": "fixture"},
		"_meta": acpFields{"steering": acpFields{"supported": true}},
	}).expect("session/new", nil).
		reply(acpFields{"sessionId": acpFixtureSession, "configOptions": acpFixtureConfig("default", "local", "medium")}).
		config("mode", "auto", acpFixtureConfig("auto", "local", "medium"))
}

// steering expects the steering call with the option that leaves an idle session's message unwritten.
func (s acpScript) steering(text string) acpScript {
	return s.expect(acpSteerMethod, acpFields{
		"sessionId": acpFixtureSession, "prompt": []acpFields{{"type": "text", "text": text}},
		"_meta": acpFields{"steering": acpFields{"idleBehavior": "promptRequired"}},
	})
}

// promptReply answers the first prompt after a steering call took the place of the last request.
func (s acpScript) promptReply(result acpFields) acpScript {
	return s.frame(acpFields{"id": steerPromptID, "result": result})
}

func (f *runnerFixture) steer(t *testing.T, turn, item uint64, text string) *runnerAction {
	t.Helper()
	return f.admit(t, &linkv1.Command{Id: fmt.Sprintf("steer-%d", item), Action: &linkv1.Command_Steer{
		Steer: &linkv1.Steer{AgentId: runnerAgent, StartId: runnerStart, Turn: turn, Item: item, Text: text},
	}}, nil)
}

type steerMatch func(*linkv1.Event) bool

func steerDelivered(item uint64, outcome linkv1.MessageDeliveryOutcome) steerMatch {
	return func(e *linkv1.Event) bool {
		d := e.GetMessageDelivered()
		return d != nil && d.GetItem() == item && d.GetOutcome() == outcome &&
			d.GetAgentId() == runnerAgent && d.GetStartId() == runnerStart && d.GetRunId() == runnerRun
	}
}

// steerIsDelivered matches a delivery report of a message sent after the start. The goal's receipt,
// which the start reports for item 1, is not one.
func steerIsDelivered(e *linkv1.Event) bool {
	return e.GetMessageDelivered() != nil && e.GetMessageDelivered().GetItem() != 1
}

func steerEnded(turn uint64) steerMatch {
	return func(e *linkv1.Event) bool { return e.GetTurnEnded() != nil && e.GetTurnEnded().GetTurn() == turn }
}

func steerEndedWith(turn uint64, outcome linkv1.TurnOutcome) steerMatch {
	return func(e *linkv1.Event) bool { return steerEnded(turn)(e) && e.GetTurnEnded().GetOutcome() == outcome }
}

func steerOutput(turn uint64) steerMatch {
	return func(e *linkv1.Event) bool { return e.GetThreadOutput() != nil && e.GetThreadOutput().GetTurn() == turn }
}

func steerCount(rows []*linkv1.Event, match steerMatch) int {
	n := 0
	for _, row := range rows {
		if match(row) {
			n++
		}
	}
	return n
}

// requireSteerOrder checks that each report appears once in the numbered order, in the given order.
// An output part matches its first part.
func requireSteerOrder(t *testing.T, rows []*linkv1.Event, order ...steerMatch) {
	t.Helper()
	last := -1
	for i, match := range order {
		found := -1
		for n, row := range rows {
			if match(row) {
				found = n
				break
			}
		}
		if found < 0 {
			t.Fatalf("report %d of the expected order was not numbered", i+1)
		}
		if found <= last {
			t.Fatalf("report %d of the expected order was numbered before report %d", i+1, i)
		}
		last = found
	}
}
