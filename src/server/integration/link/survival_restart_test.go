package linktest

import (
	"testing"

	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestSurvivalRunnerRestart is check V1 of full survival (docs/specs/2026-12-01-full-survival-design.md,
// "Paired checks"): a restart of the runner keeps the agent. A lead with one worker writes its turn
// in steps that the check releases. The runner is ended with SIGTERM, and in the other case with
// SIGKILL of its whole process group, and started again. Both agents stay working, the lead's turn
// goes on while no runner is attached, every piece of output is stored once and in order, each turn
// ends once, and no thread holds the note "runner restarted".
//
// Each case runs the real runner as a subprocess, so that the check can end it, and waits for no
// limit of the product.
func TestSurvivalRunnerRestart(t *testing.T) {
	t.Parallel()
	t.Run("Terminated", parallel(func(t *testing.T) { testSurvivalRunnerRestart(t, false) }))
	t.Run("GroupKilled", parallel(func(t *testing.T) { testSurvivalRunnerRestart(t, true) }))
}

func testSurvivalRunnerRestart(t *testing.T, groupKill bool) {
	const goal, task = "survival restart goal", "survival restart builder task"
	lead1, lead2, lead3 := "survival lead piece one.", "survival lead piece two.", "survival lead piece three."
	worker1, worker2 := "survival worker piece one.", "survival worker piece two."
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.base(id, start)
		switch {
		case again:
		case openingGoal(start) == goal:
			config.Turns = [][]sprintNineAction{{
				nineText(lead1),
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", task, nil)}),
				nineMark("working"), nineWait("go"),
				nineText(lead2), nineMark("two"), nineWait("go-on"),
				nineText(lead3),
			}}
		case openingGoal(start) == task:
			config.Turns = [][]sprintNineAction{{nineText(worker1), nineMark("busy"), nineWait("go"), nineText(worker2)}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	f.started(t, leadStart, "started")
	f.waitMarker(t, leadStart, "working")
	worker := f.workerWithTask(t, lead, task).GetId()
	workerStart, _ := f.startAgentOf(t, worker)
	f.waitMarker(t, workerStart, "busy")
	f.workingWorker(t, worker)
	starts := map[string]string{lead: leadStart, worker: workerStart}
	keepers := map[string]survivalKeeperRecord{}
	guards := map[string]sprintNineGuardRecord{}
	for agent, start := range starts {
		keepers[agent], guards[agent] = survivalKeeperOf(t, f.opts.StateDir, start), survivalGuard(t, f.opts.StateDir, start)
	}
	oldRun := f.leg.observe().hello.runID

	if groupKill {
		if unix.Kill(-f.proc.pid, unix.SIGKILL) != nil {
			t.Fatal("Could not signal the runner's process group.")
		}
		receive(t, f.proc.done, "the killed runner to exit")
	} else if code := f.proc.terminate(t); code != 0 {
		t.Fatalf("The runner exited with status %d when asked to stop, want 0.", code)
	}
	receive(t, f.leg.done, "the ended runner's stream to close")
	for agent := range starts {
		if !survivalIsKeeper(keepers[agent].KeeperPID) || !sprintFiveGroupAlive(guards[agent].GroupID) {
			t.Fatal("An agent or its keeper ended with the runner.")
		}
	}
	// The lead's turn goes on while no runner is attached. Its keeper keeps the output.
	f.release(t, leadStart, "go")
	f.waitMarker(t, leadStart, "two")

	f.proc = f.startProcess(t, nil)
	f.leg = f.nextWelcomed(t, "the restarted runner's stream")
	newRun := f.leg.observe().hello.runID
	if newRun == "" || newRun == oldRun {
		t.Fatal("The restarted runner did not open the link with a new run.")
	}
	for agent := range starts {
		waitFor(t, sprintSixWait, "the inventory to adopt the kept start into the new run", func() bool {
			return f.survivalRun(t, agent) == newRun
		})
	}
	f.release(t, leadStart, "go-on")
	f.release(t, workerStart, "go")
	f.waitThread(t, lead, "the lead's last piece", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, sprintSixAgentText(1, lead3)) != nil
	})
	f.waitThread(t, worker, "the worker's last piece", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, sprintSixAgentText(1, worker2)) != nil
	})
	f.log.wait(t, sprintSixWait, "the worker's turn to end", worker, func(agent *webv1.Agent) bool {
		return sprintFiveIdle(agent) && agent.ActiveTurn == nil
	})
	f.idle(t, lead)

	pieces := map[string][]string{lead: {lead1, lead2, lead3}, worker: {worker1, worker2}}
	for agent := range starts {
		if !survivalNever(f.log.of(agent), webv1.AgentState_AGENT_STATE_FAILED, webv1.AgentState_AGENT_STATE_STOPPED) {
			t.Fatal("An agent failed or stopped across the restart of the runner.")
		}
		items := f.thread(t, agent)
		survivalPieces(t, "first turn of an agent", sprintFiveJoinedText(sprintFiveAgentItems(items, 1)), pieces[agent]...)
		if survivalNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_RUNNER_RESTARTED) != 0 {
			t.Fatal("A thread holds the note that the runner restarted.")
		}
		if ended := f.turnsEnded(agent, 1); ended != 1 {
			t.Fatalf("The first turn of an agent ended %d times, want once.", ended)
		}
		if len(f.startsOf(agent)) != 1 {
			t.Fatal("An agent was started again across the restart of the runner.")
		}
	}
}
