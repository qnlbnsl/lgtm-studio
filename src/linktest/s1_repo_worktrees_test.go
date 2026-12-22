package linktest

import (
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The paired checks P1 and P2 of stage 1, part 5: several projects run on one repository, each lead
// in a worktree of its own, and the workers of a lead that works in a worktree.
func TestS1RepoWorktrees(t *testing.T) {
	t.Parallel()
	t.Run("SeveralProjects", parallel(testS1RepoSeveralProjects))
	t.Run("WorkersOfWorktreeLead", parallel(testS1RepoWorkersOfWorktreeLead))
}

// P1. Two projects are created on one repository and machine, one after the other. Each lead starts
// in its own worktree, on a branch of the form lgtm/<words>-<six characters>, made from the head of
// the merge target. The main checkout's branch and files are unchanged. A third project with another
// merge target starts from that target's head.
func testS1RepoSeveralProjects(t *testing.T) {
	f := newS1RepoFixture(t, lifecycleOptions{})
	mainHead := sprintSevenGit(t, f.checkout, "rev-parse", "main")
	nextHead := s1RepoCommitOn(t, f.checkout, "release/next", "next.txt", "the next release\n")
	before := s1RepoCheckout(t, f.checkout)
	f.setTurns(func(start *linkv1.StartAgent, _ bool) [][]sprintNineAction {
		return [][]sprintNineAction{{nineWhere("where.json"), nineText("the lead looked at its folder")}}
	})

	cases := []struct {
		goal, target, head string
	}{
		{"Build the import page", "", mainHead},
		{"Write the export report", "", mainHead},
		{"Prepare the next release notes", "release/next", nextHead},
	}
	folders := make(map[string]bool)
	for _, c := range cases {
		request := &webv1.CreateProjectRequest{Goal: c.goal}
		want := "main"
		if c.target != "" {
			request.MergeTarget, want = &c.target, c.target
		}
		projectID, lead := f.create(t, request)
		project := f.project(t, projectID, "the new project with its branch", func(project *webv1.Project) bool {
			return project.Branch != nil
		})
		branch := project.GetBranch()
		if project.GetKind() != webv1.ProjectKind_PROJECT_KIND_WORK || project.GetMergeTarget() != want ||
			branch != s1RepoBranch(project.GetName(), projectID) {
			t.Fatalf("The project %q is of the kind %s with the merge target %q and the branch %q, want a work project on %q with %q.",
				project.GetName(), project.GetKind(), project.GetMergeTarget(), branch, want, s1RepoBranch(project.GetName(), projectID))
		}

		startID, start := f.startAgentOf(t, lead)
		if start.GetWorktreeBranch() != branch || start.GetWorktreeStartPoint() != want ||
			sprintSevenRealPath(t, start.GetResolvedPath()) != sprintSevenRealPath(t, f.checkout) {
			t.Fatalf("The lead's start named the branch %q from %q in %s, want the project's branch from its merge target in the main checkout.",
				start.GetWorktreeBranch(), start.GetWorktreeStartPoint(), filepath.Base(start.GetResolvedPath()))
		}
		seen := f.where(t, startID, "where.json")
		worktree := sprintSevenRealPath(t, f.leadWorktree(t, lead))
		if seen.Error != "" || sprintSevenRealPath(t, seen.Folder) != worktree || worktree == sprintSevenRealPath(t, f.checkout) ||
			sprintSevenRealPath(t, seen.CommonDir) != sprintSevenRealPath(t, filepath.Join(f.checkout, ".git")) {
			t.Fatal("The lead did not work in a worktree of its own made from the main checkout's repository.")
		}
		if seen.Branch != branch || seen.Head != c.head {
			t.Fatalf("The lead's worktree holds %q at %s, want the project's branch at the head of %q.", seen.Branch, seen.Head, want)
		}
		if folders[worktree] {
			t.Fatal("Two leads share a worktree.")
		}
		folders[worktree] = true
		if after := s1RepoCheckout(t, f.checkout); after != before {
			t.Fatalf("The main checkout changed from %+v to %+v.", before, after)
		}
	}
}

// P2. The lead of a work project starts a worker without a branch and one in its checkout. The first
// works in a worktree made from the lead's commit. The second shares the lead's worktree. The lead is
// stopped while the second worker runs, and the lead's worktree stays.
func testS1RepoWorkersOfWorktreeLead(t *testing.T) {
	const goal = "Assemble the billing screens"
	const ownTask, besideTask = "stage one builder in its own worktree", "stage one builder beside its lead"
	f := newS1RepoFixture(t, lifecycleOptions{})
	f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
		switch {
		case again:
			return nil
		case openingGoal(start) == goal:
			return [][]sprintNineAction{{
				nineWhere("lead-where.json"),
				nineWait("committed"),
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "own", Arguments: sprintSevenStartArguments("builder", ownTask, nil)}),
				nineCall(sprintSevenCall{Tool: "start_worker", Result: "beside",
					Arguments: sprintSevenStartArguments("builder", besideTask, map[string]any{"in_lead_checkout": true})}),
				nineText("the lead started two builders"),
			}}
		case openingGoal(start) == ownTask:
			return [][]sprintNineAction{{nineWhere("where.json"), nineText("the builder looked at its folder")}}
		case openingGoal(start) == besideTask:
			return [][]sprintNineAction{{nineWhere("where.json"), nineWait("finish"), nineText("the builder beside its lead finished")}}
		}
		return nil
	})
	_, lead := f.create(t, &webv1.CreateProjectRequest{Goal: goal})
	leadStart, _ := f.startAgentOf(t, lead)
	leadSeen := f.where(t, leadStart, "lead-where.json")
	if leadSeen.Error != "" || sprintSevenRealPath(t, leadSeen.Folder) == sprintSevenRealPath(t, f.checkout) {
		t.Fatal("The lead of the work project did not start in a worktree.")
	}
	worktree := leadSeen.Folder
	leadCommit := s1RepoWriteCommit(t, worktree, "lead.txt", "the lead's work\n")
	f.release(t, leadStart, "committed")

	own := sprintNineAnswer(t, f.started(t, leadStart, "own"))
	ownStart, start := f.startAgentOf(t, own.WorkerID)
	// The source is the lead's worktree, which the start names as a worktree, not as the attached
	// folder (issue 1718).
	if start.GetWorktreeBranch() == "" || start.SharedClaimAgentId != nil ||
		sprintSevenRealPath(t, start.GetResolvedPath()) != sprintSevenRealPath(t, worktree) ||
		start.GetFolderTarget().GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE {
		t.Fatal("The worker without a branch did not start from its lead's worktree on a branch of its own.")
	}
	ownSeen := f.where(t, ownStart, "where.json")
	if ownSeen.Error != "" || sprintSevenRealPath(t, ownSeen.Folder) == sprintSevenRealPath(t, worktree) ||
		ownSeen.Branch != start.GetWorktreeBranch() || ownSeen.Head != leadCommit ||
		sprintSevenRealPath(t, ownSeen.CommonDir) != sprintSevenRealPath(t, filepath.Join(f.checkout, ".git")) {
		t.Fatalf("The worker worked in %s on %q at %s, want a worktree of its own made from the lead's commit.",
			filepath.Base(ownSeen.Folder), ownSeen.Branch, ownSeen.Head)
	}

	beside := sprintNineAnswer(t, f.started(t, leadStart, "beside"))
	besideStart, start := f.startAgentOf(t, beside.WorkerID)
	if start.GetSharedClaimAgentId() != lead || start.WorktreeBranch != nil {
		t.Fatal("The worker in its lead's checkout did not share the lead's claim.")
	}
	besideSeen := f.where(t, besideStart, "where.json")
	if besideSeen.Error != "" || sprintSevenRealPath(t, besideSeen.Folder) != sprintSevenRealPath(t, worktree) {
		t.Fatal("The worker in its lead's checkout did not work in its lead's worktree.")
	}

	f.idle(t, lead)
	f.stopAgent(t, lead)
	f.log.wait(t, sprintSixWait, "the lead to stop", lead, lifecycleStopped)
	if f.log.latest(beside.WorkerID).GetState() != webv1.AgentState_AGENT_STATE_WORKING {
		t.Fatal("The worker beside the lead did not run while the lead stopped.")
	}
	if _, err := os.Stat(filepath.Join(worktree, "lead.txt")); err != nil {
		t.Fatal("The lead's worktree was removed while its worker still worked in it.")
	}
	f.release(t, besideStart, "finish")
	f.log.wait(t, sprintSixWait, "the worker beside the lead to finish", beside.WorkerID, sprintFiveIdle)
}
