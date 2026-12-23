package linktest

import (
	"os"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Exercise the real lead tool, link, server assignment and runner Git operation.
// The worker stays in its folder while a sibling prunes the legacy registration.
func TestLeadRepairCheckout(t *testing.T) {
	t.Parallel()
	const goal, task = "check the worker checkout", "work in a separate folder"
	f := newSprintNineFixture(t, lifecycleOptions{})
	f.plan9 = func(id string, start *linkv1.StartAgent, _ bool) sprintNineConfig {
		config := f.base(id, start)
		switch openingGoal(start) {
		case goal:
			config.Turns = [][]sprintNineAction{{
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "worker", Arguments: sprintSevenStartArguments("builder", task, nil)}),
				nineCall(sprintSevenCall{Tool: "repair_checkout", ArgumentsFile: "target", Result: "repair"}),
				nineText("checked the checkout"),
			}}
		case task:
			config.Turns = [][]sprintNineAction{{nineText("ready")}}
		}
		return config
	}
	lead, start, _ := f.createLead(t, goal)
	worker := sprintNineAnswer(t, f.started(t, start, "worker")).WorkerID
	f.log.wait(t, sprintSixWait, "the worker to finish its turn", worker, sprintFiveIdle)
	tree := f.worktreeOf(t, worker)
	path := tree.GetWorktreePath()
	tip := sprintSevenGit(t, path, "rev-parse", "HEAD")
	pruneLegacyRegistration(t, f.checkout, path)
	f.writeArguments(t, start, "target", map[string]any{"worker_id": worker})
	record := f.record(t, start, "repair")
	requireSprintSevenGiven(t, record)
	if !record.succeeded() || record.text() != `{"ready":true,"repaired":true}` {
		t.Fatalf("repair returned %s %s", record.text(), record.Error)
	}
	if sprintSevenGit(t, path, "rev-parse", "HEAD") != tip || sprintSevenGit(t, path, "branch", "--show-current") != tree.GetBranch() {
		t.Fatal("worker did not retain its commit and branch")
	}
	f.idle(t, lead)
}

func pruneLegacyRegistration(t *testing.T, main, path string) {
	t.Helper()
	sprintSevenGit(t, main, "worktree", "unlock", path)
	if err := os.Rename(path, path+"-hidden"); err != nil {
		t.Fatal(err)
	}
	sprintSevenGit(t, main, "worktree", "prune", "--expire", "now")
	if err := os.Rename(path+"-hidden", path); err != nil {
		t.Fatal(err)
	}
}

// The lead cannot make a tool call until its checkout is open.
func TestResumeRepairsLeadCheckout(t *testing.T) {
	t.Parallel()
	f := newSprintSixFixture(t, lifecycleOptions{})
	configureGovernedLead(t, f, false)
	lead, _, _ := f.createLead(t, "continue after a registration was lost")
	f.idle(t, lead)
	path := f.log.latest(lead).GetWorktreePath()
	tip := sprintSevenGit(t, path, "rev-parse", "HEAD")
	// Prune while the lead is live. A normal stop removes a clean worktree.
	pruneLegacyRegistration(t, f.checkout, path)
	f.stopAgent(t, lead)
	f.log.wait(t, sprintSixWait, "the stopped lead to offer resume", lead, func(agent *webv1.Agent) bool {
		return lifecycleStopped(agent) && sprintSixResumable(false)(agent)
	})
	text := "continue in the original checkout"
	reply, err := f.resume(t, lead, &text)
	if err != nil || reply.GetTurn() == 0 {
		t.Fatalf("resume failed: %v", err)
	}
	second := f.start(t, 1)
	f.planMu.Lock()
	g := f.commands[second].GetCheckoutRecovery()
	f.planMu.Unlock()
	if g.GetWorktreePath() != path {
		t.Fatalf("resume lost the saved worktree assignment: %v", g)
	}
	f.waitThread(t, lead, "an answer from the restored session", func(items []*webv1.ThreadItem) bool {
		if a := f.log.latest(lead); a.GetState() == webv1.AgentState_AGENT_STATE_FAILED {
			t.Fatalf("resume failed: %v, roots %d, status %s", a.GetFailure(), len(g.RepositoryTarget.RootCommits), sprintSevenGit(t, f.checkout, "worktree", "list", "--porcelain"))
		}
		return sprintSixItem(items, sprintSixAgentText(reply.GetTurn(), sprintSixAnswer+text)) != nil
	})
	f.idle(t, lead)
	if f.log.latest(lead).GetWorktreePath() != path || sprintSevenGit(t, path, "rev-parse", "HEAD") != tip {
		t.Fatal("the resumed lead lost its folder or commit")
	}
}
