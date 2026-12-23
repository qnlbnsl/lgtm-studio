package agents

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// inventoryOf returns the one held start of a runner's inventory.
func inventoryOf(t *testing.T, r *Runner) *linkv1.HeldAgentStart {
	t.Helper()
	var starts *linkv1.AgentStarts
	if err := r.WithInventory(func(s *linkv1.AgentStarts) error { starts = s; return nil }); err != nil {
		t.Fatalf("the inventory could not be built: %v", err)
	}
	if len(starts.GetStarts()) != 1 {
		t.Fatalf("the inventory holds %d starts, want one", len(starts.GetStarts()))
	}
	return starts.GetStarts()[0]
}

// A client that attached a start's keeper in its recovery names the start kept, with its own run,
// and its end of every agent after a verified removal ends the agent and the keeper at once.
func TestKeptStartInInventoryAndEndAgents(t *testing.T) {
	// Serial. Ending the kept agent stops its process group across a client restart.
	script := acpAutoScript().turn(runnerGoal).mark("first-read").wait("never")
	f := newKeeperFixture(t, script)

	first, cancelFirst := f.open(t, "client-run-one")
	if outcome := run(t, f.ctx, first, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	f.marker(t, "first-read")
	if held := inventoryOf(t, first); held.GetKept() || held.GetRunId() != "client-run-one" {
		t.Fatal("the process that started the agent named its start kept")
	}
	if kept, _ := first.KeptStart(runnerStart); kept {
		t.Fatal("the process that started the agent reports its start as kept")
	}
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	if err := first.Shutdown(shutdown); err != nil {
		t.Fatalf("the client did not end: %v", err)
	}
	done()
	cancelFirst()

	second, cancelSecond := f.open(t, "client-run-two")
	defer cancelSecond()
	held := inventoryOf(t, second)
	if !held.GetKept() || held.GetRunId() != "client-run-two" || !held.GetProcessAlive() ||
		held.GetAgentId() != runnerAgent || held.GetStartId() != runnerStart {
		t.Fatalf("the attached start is held as %v, want kept and living with the new run", held)
	}
	if kept, alive := second.KeptStart(runnerStart); !kept || !alive {
		t.Fatal("the attached start is not reported as kept with a living keeper")
	}
	record := f.record(t, second)
	inner, err := readGuardJournal(keeperInnerJournal(record))
	if err != nil || !inner.hasProcessIdentity() {
		t.Fatal("the keeper's guard has no journal")
	}

	end, done := context.WithTimeout(f.ctx, 30*time.Second)
	defer done()
	if err := second.EndAgents(end); err != nil {
		t.Fatalf("the runner did not end its agents: %v", err)
	}
	if keeperAlive(record) {
		t.Fatal("the keeper outlived the end of every agent")
	}
	if live, err := guardGroupHasLiveMembers(inner.GroupID); err != nil || live {
		t.Fatal("the agent's process group still runs after the end of every agent")
	}
}
