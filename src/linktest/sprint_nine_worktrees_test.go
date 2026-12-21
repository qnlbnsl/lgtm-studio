package linktest

import (
	"path/filepath"
	"slices"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The checks N1, N2 and N3 of sprint 9: several workers build at once, each in a worktree of its
// own, a worker can still work in its lead's checkout, and a finished clean worktree is removed.
//
// Each case starts a server, a client and the stand-in, and waits for no limit of the product.
func TestSprintNineWorktrees(t *testing.T) {
	t.Parallel()
	t.Run("TwoWorkersAtOnce", parallel(testSprintNineTwoWorkers))
	t.Run("LeadCheckout", parallel(testSprintNineLeadCheckout))
	t.Run("RemovedWorktree", parallel(testSprintNineRemovedWorktree))
}

// N1. A lead calls start_worker twice in one turn, without a branch. Both workers start, each in
// its own worktree on a branch that the server chose, made from the lead's commit, and each answer
// names its branch. Each worker writes a file of the same name with different text. Each worktree
// holds only its own file, and the lead's checkout holds neither.
func testSprintNineTwoWorkers(t *testing.T) {
	const goal, file = "sprint nine two workers goal", "sprint-nine.txt"
	tasks := []string{"sprint nine first builder task", "sprint nine second builder task"}
	texts := []string{"the first builder's text\n", "the second builder's text\n"}
	results := []string{"first", "second"}
	f := newSprintNineFixture(t, lifecycleOptions{})
	head := sprintSevenGit(t, f.checkout, "rev-parse", "HEAD")
	f.plan9 = func(id string, start *linkv1.StartAgent, _ bool) sprintNineConfig {
		config := f.base(id, start)
		switch openingGoal(start) {
		case goal:
			config.Turns = [][]sprintNineAction{{
				nineCall(sprintSevenCall{Tool: "start_worker", Result: results[0], Arguments: sprintSevenStartArguments("builder", tasks[0], nil)}),
				nineCall(sprintSevenCall{Tool: "start_worker", Result: results[1], Arguments: sprintSevenStartArguments("builder", tasks[1], nil)}),
				nineText("the lead started two builders"),
			}}
		case tasks[0], tasks[1]:
			index := slices.Index(tasks, openingGoal(start))
			config.Turns = [][]sprintNineAction{{nineWhere("where.json"), nineWriteFile(file, texts[index]), nineText("the builder wrote its file")}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)

	var folders, branches []string
	for index, task := range tasks {
		record := f.started(t, leadStart, results[index])
		answer := sprintNineAnswer(t, record)
		worker := f.workerWithTask(t, lead, task)
		if answer.WorkerID != worker.GetId() {
			t.Fatal("The answer of start_worker named another worker than the one that started.")
		}
		stored := f.worktreeOf(t, worker.GetId())
		branch := stored.GetBranch()
		requireSprintNineServerBranch(t, branch, stored)
		if answer.Branch != branch || f.startWorkerReply(t, worker.GetId()).GetBranch() != branch {
			t.Fatalf("The answer of start_worker named the branch %q, want the worker's branch %q.", answer.Branch, branch)
		}
		workerStart, start := f.startAgentOf(t, worker.GetId())
		if start.GetWorktreeBranch() != branch || start.SharedClaimAgentId != nil {
			t.Fatal("The worker's start did not carry the server's branch, or shared its lead's claim.")
		}
		seen := f.where(t, workerStart, "where.json")
		folder := sprintSevenRealPath(t, stored.GetWorktreePath())
		if seen.Error != "" || sprintSevenRealPath(t, seen.Folder) != folder || folder == sprintSevenRealPath(t, f.checkout) {
			t.Fatal("The worker did not run in a worktree of its own, apart from its lead's checkout.")
		}
		if seen.Branch != branch || seen.Head != head ||
			sprintSevenRealPath(t, seen.CommonDir) != sprintSevenRealPath(t, filepath.Join(f.checkout, ".git")) {
			t.Fatalf("The worktree held %q at %s, want the server's branch at the lead's commit in the lead's repository.", seen.Branch, seen.Head)
		}
		f.log.wait(t, sprintSixWait, "the worker to finish its turn", worker.GetId(), sprintFiveIdle)
		folders, branches = append(folders, folder), append(branches, branch)
	}
	if folders[0] == folders[1] || branches[0] == branches[1] {
		t.Fatal("The two workers share a worktree or a branch.")
	}
	for index, folder := range folders {
		if got := sprintNineRead(t, filepath.Join(folder, file)); got != texts[index] {
			t.Fatalf("The worktree of worker %d holds %q, want only its own text.", index+1, got)
		}
		if status := sprintSevenGit(t, folder, "status", "--porcelain"); status != "?? "+file {
			t.Fatalf("The worktree of worker %d holds the changes %q, want only its own file.", index+1, status)
		}
	}
	if !sprintNineMissing(filepath.Join(f.checkout, file)) || sprintSevenGit(t, f.checkout, "status", "--porcelain") != "" ||
		sprintSevenGit(t, f.checkout, "rev-parse", "HEAD") != head {
		t.Fatal("The lead's checkout did not stay as it was.")
	}
	f.idle(t, lead)
}

// N2. A worker with in_lead_checkout starts in the lead's folder and shares the lead's claim, and
// the answer names no branch. A call with both a branch and in_lead_checkout is refused.
func testSprintNineLeadCheckout(t *testing.T) {
	const goal, task = "sprint nine lead checkout goal", "sprint nine beside the lead task"
	f := newSprintNineFixture(t, lifecycleOptions{})
	f.plan9 = func(id string, start *linkv1.StartAgent, _ bool) sprintNineConfig {
		config := f.base(id, start)
		if openingGoal(start) == goal {
			config.Turns = [][]sprintNineAction{{
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "beside",
					Arguments: sprintSevenStartArguments("builder", task, map[string]any{"in_lead_checkout": true})}),
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "both", Arguments: sprintSevenStartArguments("reviewer",
					"sprint nine refused task", map[string]any{"in_lead_checkout": true, "branch": "sprint-nine/both"})}),
				nineText("the lead started a builder beside it"),
			}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	answer := sprintNineAnswer(t, f.started(t, leadStart, "beside"))
	if answer.Branch != "" || f.startWorkerReply(t, answer.WorkerID).Branch != nil {
		t.Fatal("The answer of start_worker named a branch for a worker in its lead's checkout.")
	}
	both := f.record(t, leadStart, "both")
	requireSprintSevenGiven(t, both)
	if !both.refused() {
		t.Fatal("A call with both a branch and in_lead_checkout was not refused.")
	}

	worker := f.workerWithTask(t, lead, task)
	workerStart, start := f.startAgentOf(t, worker.GetId())
	if start.GetSharedClaimAgentId() != lead || start.WorktreeBranch != nil {
		t.Fatal("The worker in its lead's checkout did not share the lead's claim, or was given a branch.")
	}
	idle := f.log.wait(t, sprintSixWait, "the worker to answer its task", worker.GetId(), sprintFiveIdle)
	if idle.Branch != nil || idle.WorktreePath != nil {
		t.Fatal("The worker in its lead's checkout has a branch or a worktree path.")
	}
	// Since stage 1, part 5, the lead of a work project works in a worktree, and a worker in its
	// lead's checkout opens the lead's worktree ("The workers of a lead that works in a worktree" in
	// docs/specs/2026-12-01-repositories-in-full-design.md).
	leadFolder := f.log.latest(lead).GetWorktreePath()
	if leadFolder == "" ||
		sprintSevenRealPath(t, sprintSevenOpening(t, f.journal(t, workerStart)).params(t).CWD) != sprintSevenRealPath(t, leadFolder) {
		t.Fatal("The worker in its lead's checkout did not start in its lead's folder.")
	}
	f.idle(t, lead)
	if workers := slices.DeleteFunc(f.snapshot(t), func(agent *webv1.Agent) bool {
		return agent.GetStartedByAgentId() != lead
	}); len(workers) != 1 {
		t.Fatalf("The lead has %d workers, want the one beside it only.", len(workers))
	}
}

// N3. A worker that committed its work is stopped. Its worktree folder is gone, its branch holds
// the commit, and Agent.worktree_path is absent. The owner resumes it, and the stand-in receives a
// resume of its session in a worktree at the same path. A second worker that leaves an untracked
// file is stopped, and its worktree and path stay.
func testSprintNineRemovedWorktree(t *testing.T) {
	const goal = "sprint nine removed worktree goal"
	const committedTask, untrackedTask = "sprint nine committing builder task", "sprint nine untidy builder task"
	f := newSprintNineFixture(t, lifecycleOptions{})
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.base(id, start)
		switch {
		case again:
		case openingGoal(start) == goal:
			config.Turns = [][]sprintNineAction{{
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "committed", Arguments: sprintSevenStartArguments("builder", committedTask, nil)}),
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "untracked", Arguments: sprintSevenStartArguments("builder", untrackedTask, nil)}),
				nineText("the lead started two builders"),
			}}
		case openingGoal(start) == committedTask:
			config.Turns = [][]sprintNineAction{{nineWriteFile("work.txt", "committed work\n"), nineText("the builder wrote its work")}}
		case openingGoal(start) == untrackedTask:
			config.Turns = [][]sprintNineAction{{nineWriteFile("scratch.txt", "left behind\n"), nineText("the builder left a file")}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	f.started(t, leadStart, "committed")
	f.started(t, leadStart, "untracked")
	committed := f.workerWithTask(t, lead, committedTask)
	untracked := f.workerWithTask(t, lead, untrackedTask)

	// The worker that committed its work.
	stored := f.worktreeOf(t, committed.GetId())
	path, branch := stored.GetWorktreePath(), stored.GetBranch()
	f.log.wait(t, sprintSixWait, "the committing worker to finish its turn", committed.GetId(), sprintFiveIdle)
	commit := sprintNineCommit(t, path, "The worker's work")
	f.stopAgent(t, committed.GetId())
	stopped := f.log.wait(t, sprintSixWait, "the committing worker to stop", committed.GetId(), lifecycleStopped)
	if stopped.WorktreePath != nil || stopped.GetBranch() != branch {
		t.Fatal("The stopped worker's record kept its worktree path, or lost its branch.")
	}
	if !sprintNineMissing(path) {
		t.Fatal("The clean worktree of the stopped worker was not removed.")
	}
	if sprintNineBranchCommit(t, f.checkout, branch) != commit {
		t.Fatal("The worker's branch does not hold its commit after its worktree was removed.")
	}

	before := len(f.startsOf(committed.GetId()))
	if _, err := f.resume(t, committed.GetId(), nil); err != nil {
		t.Fatalf("The resume of the worker whose worktree was removed was refused (%s).", connect.CodeOf(err))
	}
	resumed := f.nextStart(t, committed.GetId(), before)
	if start := f.command(resumed); start.GetWorktreeBranch() != branch {
		t.Fatalf("The resume of the worker carried the branch %q, want its stored branch %q.", start.GetWorktreeBranch(), branch)
	}
	again := f.log.wait(t, sprintSixWait, "the resumed worker to answer in its worktree", committed.GetId(), func(agent *webv1.Agent) bool {
		return sprintFiveIdle(agent) && agent.GetWorktreePath() != ""
	})
	if filepath.Clean(again.GetWorktreePath()) != filepath.Clean(path) {
		t.Fatal("The resumed worker's worktree is not at the path of the removed one.")
	}
	opening := sprintSevenOpening(t, f.journal(t, resumed))
	if opening.Method != "session/resume" || opening.params(t).SessionID != sprintNineSession(committed.GetId()) ||
		sprintSevenRealPath(t, opening.params(t).CWD) != sprintSevenRealPath(t, path) {
		t.Fatal("The stand-in did not receive a resume of the worker's session in a worktree at the same path.")
	}
	if sprintSevenGit(t, path, "rev-parse", "HEAD") != commit {
		t.Fatal("The worktree made again does not hold the worker's commit.")
	}

	// The worker that left an untracked file.
	kept := f.worktreeOf(t, untracked.GetId())
	f.log.wait(t, sprintSixWait, "the untidy worker to finish its turn", untracked.GetId(), sprintFiveIdle)
	f.stopAgent(t, untracked.GetId())
	stoppedKept := f.log.wait(t, sprintSixWait, "the untidy worker to stop", untracked.GetId(), lifecycleStopped)
	if stoppedKept.GetWorktreePath() != kept.GetWorktreePath() {
		t.Fatal("The stopped worker with an untracked file lost its worktree path.")
	}
	if sprintNineRead(t, filepath.Join(kept.GetWorktreePath(), "scratch.txt")) != "left behind\n" {
		t.Fatal("The worktree with an untracked file was removed.")
	}
}
