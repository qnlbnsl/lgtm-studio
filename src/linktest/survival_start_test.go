package linktest

import (
	"slices"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestSurvivalClientRestartDuringStart extends check V1 of full survival
// (docs/specs/2026-12-01-full-survival-design.md, "What the owner sees when this part is done"): the
// client crashes while a lead is still starting, and the lead's keeper outlives it. The keeper holds
// its setup before it writes the goal, through the client's checkpoint, while the client is killed
// and while the restarted client gets the start's next attempt. The restarted client answers that
// attempt from the keeper instead of as interrupted, so the lead starts in the new run and never
// fails. Before the fix the lead failed with "start interrupted" (finding M1 of the conformance
// review of full survival).
//
// The case runs the real client as a subprocess, so that the check can kill it, and waits for no
// limit of the product.
func TestSurvivalClientRestartDuringStart(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	f := newLifecycleFixture(t, lifecycleOptions{process: true, firstHolds: []string{lifecyclePromptWrite}})
	f.useScenario(lifecycleRunning)
	lead, start, _ := f.createLead(t, "survival start restart goal")
	old := f.proc
	if call := old.waitHeld(t, lifecyclePromptWrite, 1); call.Agent != lead || call.ID != start {
		t.Fatal("The start did not pause before its goal was written.")
	}
	oldRun := f.leg.observe().hello.runID

	old.kill(t)
	receive(t, f.leg.done, "the killed client's stream to close")
	next := f.startProcess(t, []string{lifecyclePromptWrite})
	f.proc = next
	f.leg = f.nextWelcomed(t, "the restarted client's stream")
	newRun := f.leg.observe().hello.runID
	if newRun == "" || newRun == oldRun {
		t.Fatal("The restarted client did not open the link with a new run.")
	}
	if call := next.waitHeld(t, lifecyclePromptWrite, 1); call.Agent != lead || call.ID != start {
		t.Fatal("The keeper's held setup did not reach the restarted client.")
	}
	// The server sends the start's next attempt after the restarted client's inventory. The keeper
	// is still in its setup when the restarted client takes it.
	waitFor(t, 45*time.Second, "the start's next attempt to reach the restarted client", func() bool {
		return slices.ContainsFunc(f.leg.observeSprintFive().commands, func(command sprintFiveRelayCommand) bool {
			return command.commandID == start
		})
	})
	next.release(t, lifecyclePromptWrite, 1)

	settled := f.log.wait(t, 45*time.Second, "the lead to work on its goal or to fail", lead, func(agent *webv1.Agent) bool {
		return lifecycleWorking(agent) || agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED
	})
	if settled.GetState() == webv1.AgentState_AGENT_STATE_FAILED {
		t.Fatalf("The lead failed with %v across the restart of the client during its start.", settled.GetFailure().GetReason())
	}
	f.waitMarker(t, start, "goal-read")
	waitFor(t, 45*time.Second, "the restarted client's answer to the start", func() bool {
		_, answered := f.resultOf(f.leg, start, 0)
		return answered
	})
	if result, _ := f.resultOf(f.leg, start, 0); result.outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("The restarted client answered the start with %v, want done.", result.outcome)
	}
	if !survivalNever(f.log.of(lead), webv1.AgentState_AGENT_STATE_FAILED, webv1.AgentState_AGENT_STATE_STOPPED) {
		t.Fatal("The lead failed or stopped across the restart of the client during its start.")
	}
	if run := scalar[string](t, f.db, "SELECT coalesce((SELECT run_id FROM agents WHERE id=$1), '')", lead); run != newRun {
		t.Fatal("The lead did not start in the restarted client's run.")
	}
	prompts := slices.DeleteFunc(slices.Concat(old.calls(t, lifecyclePromptWrite), next.calls(t, lifecyclePromptWrite)),
		func(call lifecycleFileCall) bool { return call.ID != start })
	if len(prompts) != 2 {
		t.Fatalf("The goal's write was reached %d times, want once in each client.", len(prompts))
	}
}
