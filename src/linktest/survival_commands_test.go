package linktest

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestSurvivalCommandsAcrossRestart holds checks V2 and V3 of full survival
// (docs/specs/2026-12-01-full-survival-design.md, "Paired checks").
//
//   - SteerHandedToKeeper (V2): a Steer is handed to the keeper, and the client is killed before its
//     result. The message is delivered once, and the command is settled done ("Commands across a
//     restart of the client are answered once").
//   - ToolCallWhileClientDown (V2): a start_worker call is made while the client is down for 20
//     seconds. Exactly one worker starts, and the lead's call returns its answer ("LGTM Studio's
//     tools across each restart": the keeper holds a tool call while no client is attached).
//   - ToolCallWhileServerAway (V3): the server is away while a lead's tool call waits. The call
//     returns once after the server is back, and the turn goes on ("The client holds a tool call
//     while the server is away").
//
// The two waits of 20 and 40 seconds are the outages that these checks prove. Each is longer than
// a limit that the design removed: the tools process's earlier wait of 30 seconds counts from the
// call, and the 20 seconds of V2 come on top of the restart. V3 uses 40 seconds instead of the
// design's 60, because 40 already exceeds the earlier 30-second budget of a call and each further
// second only lengthens the test.
func TestSurvivalCommandsAcrossRestart(t *testing.T) {
	t.Parallel()
	t.Run("SteerHandedToKeeper", parallel(testSurvivalSteerHandedToKeeper))
	t.Run("ToolCallWhileClientDown", parallel(func(t *testing.T) { testSurvivalToolCallOutage(t, true) }))
	t.Run("ToolCallWhileServerAway", parallel(func(t *testing.T) { testSurvivalToolCallOutage(t, false) }))
}

func testSurvivalSteerHandedToKeeper(t *testing.T) {
	const goal, message = "survival steer goal", "survival steer message"
	const echo = "survival heard: "
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.base(id, start)
		if !again && openingGoal(start) == goal {
			config.Turns = [][]sprintNineAction{{nineMark("working"), nine(sevenSteered(1)), nine(sevenEcho(echo))}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	f.waitMarker(t, leadStart, "working")
	f.log.wait(t, sprintSixWait, "the lead to work on its goal", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_WORKING
	})
	keeper := survivalKeeperOf(t, f.opts.StateDir, leadStart)
	f.release(t, leadStart, "hold-steer")
	if _, err := f.message(t, lead, message); err != nil {
		t.Fatalf("The message to the working lead was refused (%s).", connect.CodeOf(err))
	}
	// The stand-in holds its answer, so the keeper took the Steer and has no outcome yet.
	f.waitMarker(t, leadStart, "steer-held")
	if count := scalar[int64](t, f.db, "SELECT count(*) FROM link_commands WHERE machine_id=$1 AND action='steer'", f.id); count != 1 {
		t.Fatalf("The server holds %d Steer commands, want one.", count)
	}
	id := scalar[string](t, f.db, "SELECT id FROM link_commands WHERE machine_id=$1 AND action='steer'", f.id)
	if scalar[bool](t, f.db, "SELECT outcome IS NOT NULL FROM link_commands WHERE id=$1", id) {
		t.Fatal("The Steer had a result before the agent answered it.")
	}

	f.proc.kill(t)
	receive(t, f.leg.done, "the killed client's stream to close")
	if !survivalIsKeeper(keeper.KeeperPID) {
		t.Fatal("The keeper ended with the client.")
	}
	f.proc = f.startProcess(t, nil)
	f.leg = f.nextWelcomed(t, "the restarted client's stream")
	f.release(t, leadStart, "release-steer")
	settled := func() bool {
		return scalar[bool](t, f.db, "SELECT coalesce((SELECT outcome='done' AND finished_at IS NOT NULL FROM link_commands WHERE id=$1), false)", id)
	}
	for deadline := time.Now().Add(sprintSixWait); !settled(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("The Steer did not settle done. Its command: %s. The end of the restarted client's log: %s",
				scalar[string](t, f.db, "SELECT format('attempt %s, outcome %s, dispatched %s', attempt, coalesce(outcome, 'none'), dispatched) FROM link_commands WHERE id=$1", id),
				survivalClientLog(f.proc))
		}
	}
	f.idle(t, lead)

	steering := sprintSixCalls(f.journal(t, leadStart), "_session/steering")
	if len(steering) != 1 || !strings.Contains(steering[0].text(t), message) {
		t.Fatalf("The lead's session received the message %d times, want once.", len(steering))
	}
	items := f.thread(t, lead)
	if strings.Count(sprintFiveJoinedText(sprintFiveAgentItems(items, 1)), echo+message) != 1 {
		// Issue 1879 saw the echoed text missing once and could not say where it went.
		t.Fatalf("The lead's first turn does not hold the echoed message once. The thread: %s. The end of the restarted client's log: %s",
			survivalThread(items), survivalClientLog(f.proc))
	}
	survivalPieces(t, "lead's first turn", sprintFiveJoinedText(sprintFiveAgentItems(items, 1)), echo+message)
	sent := sprintSixItem(items, sprintSixUser(message))
	if sent == nil || sent.GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_STEERED {
		t.Fatal("The thread does not show the message as steered into the turn.")
	}
	if !survivalNever(f.log.of(lead), webv1.AgentState_AGENT_STATE_FAILED, webv1.AgentState_AGENT_STATE_STOPPED) ||
		len(f.startsOf(lead)) != 1 {
		t.Fatal("The lead failed, stopped or started again across the restart of the client.")
	}
	for _, leg := range f.allLegs() {
		for _, result := range leg.observe().results {
			if result.id == id && result.outcome != commandDone {
				t.Fatalf("A result of the Steer was %s, want only done.", result.outcome)
			}
		}
	}
}

// survivalThread describes each item of a thread in one line, for a failure's message.
func survivalThread(items []*webv1.ThreadItem) string {
	lines := make([]string, 0, len(items))
	for _, item := range items {
		lines = append(lines, fmt.Sprintf("#%d turn %d %s %s %q", item.GetNumber(), item.GetTurn(), item.GetKind(), item.GetDelivery(), item.GetText()))
	}
	return strings.Join(lines, "; ")
}

// testSurvivalToolCallOutage lets a lead call start_worker while the client is down (V2) or while
// the server is away (V3), keeps the outage, and then ends it.
func testSurvivalToolCallOutage(t *testing.T, clientDown bool) {
	goal, task, outage := "survival server away goal", "survival server away builder task", 40*time.Second
	if clientDown {
		goal, task, outage = "survival client down goal", "survival client down builder task", 20*time.Second
	}
	const after = "survival text after the call."
	f := newSprintNineFixture(t, lifecycleOptions{process: clientDown})
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.base(id, start)
		if !again && openingGoal(start) == goal {
			config.Turns = [][]sprintNineAction{{
				nineMark("ready"), nineWait("go"), nineMark("calling"),
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", task, nil)}),
				nineMark("called"), nineText(after),
			}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	f.waitMarker(t, leadStart, "ready")
	keeper := survivalKeeperOf(t, f.opts.StateDir, leadStart)
	if clientDown {
		f.proc.kill(t)
		receive(t, f.leg.done, "the killed client's stream to close")
	} else {
		f.cut(t)
		waitForClient(t, f.page, f.id, webv1.ClientState_CLIENT_STATE_OFFLINE)
	}
	f.release(t, leadStart, "go")
	f.waitMarker(t, leadStart, "calling")
	select {
	case <-time.After(outage):
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	if len(f.agentsWhere(sprintSevenWorkerOf(lead))) != 0 || !lifecycleFileAbsent(f.marker(leadStart, "called")) {
		t.Fatal("The tool call was answered during the outage.")
	}
	if !survivalIsKeeper(keeper.KeeperPID) {
		t.Fatal("The keeper ended during the outage.")
	}
	if clientDown {
		f.proc = f.startProcess(t, nil)
		f.leg = f.nextWelcomed(t, "the restarted client's stream")
	} else {
		f.reopen(t)
	}

	answer := sprintNineAnswer(t, f.started(t, leadStart, "started"))
	f.waitMarker(t, leadStart, "called")
	f.idle(t, lead)
	workers := f.agentsWhere(sprintSevenWorkerOf(lead))
	if len(workers) != 1 || workers[0].GetId() != answer.WorkerID || workers[0].GetTask() != task {
		t.Fatalf("The lead has %d workers after its one call, want exactly the one that the call named.", len(workers))
	}
	var calls []string
	for _, call := range f.relay.sideCalls() {
		request, ok := call.request.(*linkv1.CallToolRequest)
		if call.method == "CallTool" && ok && request.GetStartWorker() != nil && !call.failed {
			calls = append(calls, request.GetCallId())
		}
	}
	if len(calls) == 0 || slices.ContainsFunc(calls, func(id string) bool { return id != calls[0] }) {
		t.Fatal("The answered calls of start_worker do not share one call identifier.")
	}
	survivalPieces(t, "lead's first turn", sprintFiveJoinedText(sprintFiveAgentItems(f.thread(t, lead), 1)), after)
	if !survivalNever(f.log.of(lead), webv1.AgentState_AGENT_STATE_FAILED, webv1.AgentState_AGENT_STATE_STOPPED) ||
		len(f.startsOf(lead)) != 1 {
		t.Fatal("The lead failed, stopped or started again across the outage.")
	}
}
