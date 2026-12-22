package linktest

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestStageOnePermissionsKeptRequest checks where permissions meet full survival (permissions
// design, "Where this part meets the other parts", part 1): a restart of the client alone keeps the
// agent in its keeper, and the request on which the agent waits stays open. The client is killed
// while the lead waits on a request, and its keeper lives on. The restarted client adopts the start,
// the request is still open, and the owner's answer reaches the stand-in, whose turn goes on.
//
// The check runs the real client as a subprocess, so that it can kill it, and waits for no limit
// of the product.
func TestStageOnePermissionsKeptRequest(t *testing.T) {
	t.Parallel()
	const goal = "stage one permissions kept request goal"
	const after = "the turn goes on after the restart"
	f := newStageOnePermissionsFixture(t, lifecycleOptions{process: true})
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.permissionConfig(id, start)
		config.Turns = [][]sprintSevenAction{{
			stageOneAsk("kept", stageOneClaudeCommand("toolu_kept", "make kept")),
			sevenText(after),
		}}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	waiting := f.waitRequest(t, "the lead's open request for make kept", stageOneOpen(stageOneCommand(lead, "make kept")))
	keeper, guard := survivalKeeperOf(t, f.opts.StateDir, leadStart), survivalGuard(t, f.opts.StateDir, leadStart)
	oldRun := f.leg.observe().hello.runID

	f.proc.kill(t)
	receive(t, f.leg.done, "the killed client's stream to close")
	if !survivalIsKeeper(keeper.KeeperPID) || !sprintFiveGroupAlive(guard.GroupID) {
		t.Fatal("The lead or its keeper ended with the client.")
	}
	f.proc = f.startProcess(t, nil)
	f.leg = f.nextWelcomed(t, "the restarted client's stream")
	newRun := f.leg.observe().hello.runID
	if newRun == "" || newRun == oldRun {
		t.Fatal("The restarted client did not open the link with a new run.")
	}
	waitFor(t, sprintSixWait, "the inventory to adopt the kept start into the new run", func() bool {
		return scalar[string](t, f.db, "SELECT coalesce((SELECT run_id FROM agents WHERE id=$1), '')", lead) == newRun
	})
	// The adoption and the closing of the start's other requests happen in one write, so the
	// request is open after it or never again.
	if open := f.matching(t, stageOneOpen(func(r *webv1.Request) bool { return r.GetId() == waiting.GetId() })); len(open) != 1 {
		closed := f.matching(t, func(r *webv1.Request) bool { return r.GetId() == waiting.GetId() })
		outcome := webv1.RequestOutcome_REQUEST_OUTCOME_UNSPECIFIED
		if len(closed) == 1 {
			outcome = closed[0].GetOutcome()
		}
		t.Fatalf("The request on which the kept lead waits closed across the restart of the client, as %s.", outcome)
	}

	answered := f.decide(t, waiting, webv1.RequestDecision_REQUEST_DECISION_ALLOW, nil)
	if answered.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED {
		t.Fatalf("The allowed request closed as %s.", answered.GetOutcome())
	}
	if step := f.step(t, leadStart, "kept"); step.Outcome != "selected" || step.Option != "allow-once" {
		t.Fatalf("The stand-in received %s %q after the restart, want its option allow-once.", step.Outcome, step.Option)
	}
	f.waitThread(t, lead, "the lead's text after the answer", func(items []*webv1.ThreadItem) bool {
		return stageOneThreadItem(items, stageOneText(after)) != nil
	})
	if !survivalNever(f.log.of(lead), webv1.AgentState_AGENT_STATE_FAILED, webv1.AgentState_AGENT_STATE_STOPPED) {
		t.Fatal("The lead failed or stopped across the restart of the client.")
	}
}
