package linktest

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// P4 of stage 1, part 5. merge_project into a working branch merges at once, without the main
// checkout's branch changing. merge_project into the base branch waits. ApproveMerge merges it, and
// the base branch holds the merge commit. A conflicting branch is refused with its files, and the
// target and the main checkout are as they were. Only a conflict demands action from the repository agent.
func TestS1RepoMerges(t *testing.T) {
	t.Parallel()
	const agentGoal = "Merge the finished projects"
	const working = "work"
	const conflicted = "shared.txt"
	f := newS1RepoFixture(t, lifecycleOptions{})
	sprintSevenGit(t, f.checkout, "branch", working)
	f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
		if again || openingGoal(start) != agentGoal {
			return nil
		}
		return [][]sprintNineAction{{
			nineCall(sprintSevenCall{Tool: "merge_project", Result: "merge-working", ArgumentsFile: "merge-working-arguments"}),
			nineCall(sprintSevenCall{Tool: "merge_project", Result: "merge-base", ArgumentsFile: "merge-base-arguments"}),
			nineCall(sprintSevenCall{Tool: "merge_project", Result: "merge-conflict", ArgumentsFile: "merge-conflict-arguments"}),
			nineText("the repository agent asked for three merges"),
		}}
	})
	agent, _, agentStart := f.repositoryAgent(t, agentGoal)

	// Three projects of the owner, each with one commit of its lead.
	target := working
	toWorking, toWorkingLead := f.create(t, &webv1.CreateProjectRequest{Goal: "Write the alpha page", MergeTarget: &target})
	toBase, toBaseLead := f.create(t, &webv1.CreateProjectRequest{Goal: "Write the beta page"})
	clashing, clashingLead := f.create(t, &webv1.CreateProjectRequest{Goal: "Write the clashing page", MergeTarget: &target})
	toWorkingHead := s1RepoWriteCommit(t, f.leadWorktree(t, toWorkingLead), conflicted, "the alpha text\n")
	toBaseHead := s1RepoWriteCommit(t, f.leadWorktree(t, toBaseLead), "beta.txt", "the beta text\n")
	s1RepoWriteCommit(t, f.leadWorktree(t, clashingLead), conflicted, "the clashing text\n")
	before := s1RepoCheckout(t, f.checkout)

	// A merge into a working branch merges at once, in a temporary worktree of the target.
	f.writeArguments(t, agentStart, "merge-working-arguments", map[string]any{"project_id": toWorking})
	if outcome := s1RepoText(f.fields(t, agentStart, "merge-working"), "outcome"); outcome != "sent" {
		t.Fatalf("merge_project into a working branch answered %q, want sent.", outcome)
	}
	merged := f.project(t, toWorking, "the merge into the working branch", func(project *webv1.Project) bool {
		return project.GetMerge().GetState() == webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGED
	}).GetMerge()
	workingCommit := merged.GetMergeCommit()
	s1RepoRequireMergeCommit(t, f.checkout, working, workingCommit, toWorkingHead)
	if after := s1RepoCheckout(t, f.checkout); after != before {
		t.Fatalf("The merge into a working branch changed the main checkout from %+v to %+v.", before, after)
	}
	f.passiveMerge(t, agent, toWorkingLead, "the notice of the merge into the working branch", toWorking, workingCommit)

	// A merge into the base branch waits for the owner, whose approval merges it.
	f.writeArguments(t, agentStart, "merge-base-arguments", map[string]any{"project_id": toBase})
	if outcome := s1RepoText(f.fields(t, agentStart, "merge-base"), "outcome"); outcome != "waiting_for_owner" {
		t.Fatalf("merge_project into the base branch answered %q, want waiting_for_owner.", outcome)
	}
	waiting := f.project(t, toBase, "the merge that waits for the owner", func(project *webv1.Project) bool {
		return project.GetMerge().GetState() == webv1.ProjectMergeState_PROJECT_MERGE_STATE_WAITING_FOR_OWNER
	}).GetMerge()
	if waiting.GetTarget() != "main" || waiting.GetApproved() {
		t.Fatalf("The waiting merge targets %q and is approved %v, want the base branch without an approval.", waiting.GetTarget(), waiting.GetApproved())
	}
	if after := s1RepoCheckout(t, f.checkout); after != before {
		t.Fatal("A merge into the base branch changed the main checkout before the owner approved it.")
	}
	if _, err := f.projects.ApproveMerge(t.Context(), s1RepoKeyed(&webv1.ApproveMergeRequest{ProjectId: toBase})); err != nil {
		t.Fatalf("The owner's approval of the waiting merge failed (%s).", connect.CodeOf(err))
	}
	f.passiveMerge(t, agent, toBaseLead, "the notice of the owner's approval", toBase, "The owner approved the merge")
	baseCommit := f.project(t, toBase, "the approved merge into the base branch", func(project *webv1.Project) bool {
		return project.GetMerge().GetState() == webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGED
	}).GetMerge().GetMergeCommit()
	s1RepoRequireMergeCommit(t, f.checkout, "main", baseCommit, toBaseHead)
	if after := s1RepoCheckout(t, f.checkout); after.branch != "main" || after.head != baseCommit || after.status != "" {
		t.Fatalf("After the merge into the base branch the main checkout is %+v, want main at the merge commit and clean.", after)
	}
	f.passiveMerge(t, agent, toBaseLead, "the notice of the merge into the base branch", toBase, baseCommit)

	// A merge that conflicts is undone, and its files are named.
	afterBase := s1RepoCheckout(t, f.checkout)
	f.writeArguments(t, agentStart, "merge-conflict-arguments", map[string]any{"project_id": clashing})
	if outcome := s1RepoText(f.fields(t, agentStart, "merge-conflict"), "outcome"); outcome != "sent" {
		t.Fatalf("merge_project of the clashing project answered %q, want sent.", outcome)
	}
	refused := f.project(t, clashing, "the refused merge of the clashing project", func(project *webv1.Project) bool {
		return project.GetMerge().GetState() == webv1.ProjectMergeState_PROJECT_MERGE_STATE_REFUSED
	}).GetMerge()
	if refused.GetRefusal() != webv1.MergeRefusalReason_MERGE_REFUSAL_REASON_CONFLICT ||
		len(refused.GetConflictedPaths()) != 1 || refused.GetConflictedPaths()[0] != conflicted || refused.GetConflictedPathsCut() {
		t.Fatalf("The clashing merge was refused with %s and the files %v, want a conflict in %s.",
			refused.GetRefusal(), refused.GetConflictedPaths(), conflicted)
	}
	if head := sprintSevenGit(t, f.checkout, "rev-parse", working); head != workingCommit {
		t.Fatal("The refused merge changed its target branch.")
	}
	if after := s1RepoCheckout(t, f.checkout); after != afterBase {
		t.Fatalf("The refused merge changed the main checkout from %+v to %+v.", afterBase, after)
	}
	if list := sprintSevenGit(t, f.checkout, "worktree", "list", "--porcelain"); strings.Contains(list, "/merges/") {
		t.Fatal("A temporary worktree of a merge was left behind.")
	}
	f.notice(t, agent, clashingLead, "the notice of the refused merge", clashing, "was refused", "- "+conflicted)
}

// s1RepoRequireMergeCommit checks that a branch holds a merge commit without fast-forward, whose
// second parent is the project's branch head.
func s1RepoRequireMergeCommit(t *testing.T, checkout, branch, commit, projectHead string) {
	t.Helper()
	if commit == "" || sprintSevenGit(t, checkout, "rev-parse", branch) != commit {
		t.Fatalf("The branch %s does not hold the merge commit %q.", branch, commit)
	}
	parents := strings.Fields(sprintSevenGit(t, checkout, "rev-list", "--parents", "-n", "1", commit))
	if len(parents) != 3 || parents[2] != projectHead {
		t.Fatalf("The merge commit on %s has the parents %v, want two with the project's head second.", branch, parents[1:])
	}
}

// An informational merge update is visible on the board without an interrupt.
func (f *s1RepoFixture) passiveMerge(t *testing.T, agent, author, what, project, text string) {
	t.Helper()
	waitFor(t, sprintSixWait, what, func() bool {
		return scalar[bool](t, f.db, `SELECT EXISTS(SELECT 1 FROM posts WHERE project_id=$1 AND author_agent_id=$2 AND $3=ANY(to_agent_ids) AND strpos(text,$4)>0 AND NOT needs_reply AND NOT action_required)`, project, author, agent, text)
	})
	if len(sprintSevenNotices(f.thread(t, agent), author)) > 0 {
		t.Fatal("A passive merge update interrupted the repository agent.")
	}
}
