package linktest

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// P7 of stage 1, part 5: the owner's screens. The design asks for this check in the browser against
// a real server. A paired check cannot drive a browser, so it makes the calls that the owner's
// screens make, in the order of the design's sentence, against the real server and client: the
// owner starts the repository agent on a folder, talks to it, approves a waiting merge, sees the
// base branch's activity, starts a project from a plan line, archives the finished project, and
// finds it among all projects as archived. The screens' own rendering of these records is checked
// by the browser specs of the website against its scripted server.
func TestS1RepoOwnerScreens(t *testing.T) {
	t.Parallel()
	const agentGoal = "Plan and merge the shop's work"
	const lineTitle = "Write the gift card page"
	const ownerAsks = "Please merge the gift card page."
	const agentAnswers = "I asked to merge the gift card page."
	f := newS1RepoFixture(t, lifecycleOptions{})
	f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
		if again || openingGoal(start) != agentGoal {
			return nil
		}
		return [][]sprintNineAction{
			{
				nineCall(sprintSevenCall{Tool: "set_plan_goal", Result: "line", Arguments: map[string]any{"title": lineTitle, "state": "open"}}),
				nineText("the repository agent wrote the plan"),
			},
			{
				nineCall(sprintSevenCall{Tool: "merge_project", Result: "merge", ArgumentsFile: "merge-arguments"}),
				nineText(agentAnswers),
			},
		}
	})

	// The owner starts the repository agent on the folder, and it writes a line of the plan.
	agent, repositoryProject, agentStart := f.repositoryAgent(t, agentGoal)
	line := s1RepoText(f.fields(t, agentStart, "line"), "goal_id")
	f.log.wait(t, sprintSixWait, "the repository agent to finish its first turn", agent, sprintFiveIdle)

	// The owner starts a project from the plan line, and its lead commits.
	projectID, lead := f.create(t, &webv1.CreateProjectRequest{Goal: lineTitle, PlanGoalId: &line})
	f.repository(t, f.repositoryID, "the plan line that shows the project", func(repository *webv1.Repository) bool {
		return slices.ContainsFunc(repository.GetPlan(), func(goal *webv1.PlanGoal) bool {
			return goal.GetId() == line && goal.GetProjectId() == projectID
		})
	})
	leadHead := s1RepoWriteCommit(t, f.leadWorktree(t, lead), "gift-card.txt", "the gift card page\n")

	// The owner talks to the repository agent, which asks for the merge into the base branch.
	f.writeArguments(t, agentStart, "merge-arguments", map[string]any{"project_id": projectID})
	if _, err := f.message(t, agent, ownerAsks); err != nil {
		t.Fatalf("The owner's message to the repository agent was refused (%s).", sprintSevenErr(err))
	}
	if outcome := s1RepoText(f.fields(t, agentStart, "merge"), "outcome"); outcome != "waiting_for_owner" {
		t.Fatalf("merge_project into the base branch answered %q, want waiting_for_owner.", outcome)
	}
	f.waitThread(t, agent, "the owner's message and the agent's answer", func(items []*webv1.ThreadItem) bool {
		asked := slices.IndexFunc(items, func(item *webv1.ThreadItem) bool {
			return item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_USER && item.GetText() == ownerAsks
		})
		return asked >= 0 && slices.ContainsFunc(items[asked:], func(item *webv1.ThreadItem) bool {
			return item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT && item.GetText() == agentAnswers
		})
	})

	// The command center shows the waiting merge, and the owner approves it.
	f.project(t, projectID, "the merge that waits for the owner", func(project *webv1.Project) bool {
		merge := project.GetMerge()
		return merge.GetState() == webv1.ProjectMergeState_PROJECT_MERGE_STATE_WAITING_FOR_OWNER && merge.GetTarget() == "main" && !merge.GetApproved()
	})
	if _, err := f.projects.ApproveMerge(t.Context(), s1RepoKeyed(&webv1.ApproveMergeRequest{ProjectId: projectID})); err != nil {
		t.Fatalf("The owner's approval of the waiting merge failed (%s).", connect.CodeOf(err))
	}
	mergeCommit := f.project(t, projectID, "the approved merge", func(project *webv1.Project) bool {
		return project.GetMerge().GetState() == webv1.ProjectMergeState_PROJECT_MERGE_STATE_MERGED
	}).GetMerge().GetMergeCommit()
	s1RepoRequireMergeCommit(t, f.checkout, "main", mergeCommit, leadHead)

	// The base branch's activity starts with the merge commit.
	base, err := f.projects.ReadBaseBranch(t.Context(), s1RepoKeyed(&webv1.ReadBaseBranchRequest{RepositoryId: f.repositoryID}))
	if err != nil || len(base.Msg.GetCommits()) == 0 || base.Msg.GetCommits()[0].GetCommit() != mergeCommit {
		t.Fatalf("ReadBaseBranch answered %v (%s), want the merge commit first.", base, sprintSevenErr(err))
	}

	// A project whose lead still works is not archived. Once its lead stopped, it is.
	_, err = f.projects.ArchiveProject(t.Context(), s1RepoKeyed(&webv1.ArchiveProjectRequest{ProjectId: projectID}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("ArchiveProject of a project with a live lead answered %s, want failed_precondition.", sprintSevenErr(err))
	}
	f.stopAgent(t, lead)
	f.log.wait(t, sprintSixWait, "the lead to stop", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED
	})
	archived, err := f.projects.ArchiveProject(t.Context(), s1RepoKeyed(&webv1.ArchiveProjectRequest{ProjectId: projectID}))
	if err != nil || !archived.Msg.GetProject().GetArchived() {
		t.Fatalf("ArchiveProject of the finished project answered %v (%s), want it archived.", archived, sprintSevenErr(err))
	}

	// All projects still holds it, marked archived, which the filter for archived projects shows.
	f.project(t, projectID, "the archived project among all projects", (*webv1.Project).GetArchived)
	if _, err := f.resume(t, lead, nil); err == nil {
		t.Error("The lead of an archived project was resumed.")
	}
	_, err = f.projects.ArchiveProject(t.Context(), s1RepoKeyed(&webv1.ArchiveProjectRequest{ProjectId: repositoryProject}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("ArchiveProject of the repository project answered %s, want invalid_argument.", sprintSevenErr(err))
	}
}
