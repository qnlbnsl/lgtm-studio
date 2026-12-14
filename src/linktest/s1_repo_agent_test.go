package linktest

import (
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// P3 of stage 1, part 5. A stand-in repository agent calls start_project. The project's lead starts
// with the goal, the merge target and the registry's choice for a lead. The lead finishes a turn, and
// the repository agent receives the notice with the answer. read_project, message_project and
// stop_project act on the lead. A project lead's own list_workers holds no project, and a project
// lead's call of start_project is refused.
func TestS1RepoAgentCoordinates(t *testing.T) {
	const agentGoal = "Coordinate the work on this repository"
	const projectGoal = "Draft the onboarding checklist"
	const target = "integration"
	const answer = "the project lead drafted the checklist"
	const message = "Add a line about the welcome email"
	f := newS1RepoFixture(t, lifecycleOptions{})
	targetHead := s1RepoCommitOn(t, f.checkout, target, "integration.txt", "the integration branch\n")
	f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
		switch {
		case again:
			return nil
		case openingGoal(start) == agentGoal:
			return [][]sprintNineAction{{
				nineCall(sprintSevenCall{Tool: "start_project", Result: "start-project", Arguments: map[string]any{
					"goal": projectGoal, "work_area": "backend", "merge_target": target}}),
				nineCall(sprintSevenCall{Tool: "read_project", Result: "read-project", ArgumentsFile: "read-arguments"}),
				nineCall(sprintSevenCall{Tool: "list_projects", Result: "list-projects"}),
				nineCall(sprintSevenCall{Tool: "list_workers", Result: "list-workers"}),
				nineCall(sprintSevenCall{Tool: "message_project", Result: "message-project", ArgumentsFile: "message-arguments"}),
				nineCall(sprintSevenCall{Tool: "stop_project", Result: "stop-project", ArgumentsFile: "stop-arguments"}),
				nineText("the repository agent coordinated its project"),
			}}
		case openingGoal(start) == projectGoal:
			return [][]sprintNineAction{{
				nineCall(sprintSevenCall{Tool: "list_workers", Result: "lead-list-workers"}),
				nineCall(sprintSevenCall{Tool: "start_project", Result: "lead-start-project", Arguments: map[string]any{
					"goal": "A project that a project lead may not start", "work_area": "backend"}}),
				nineText(answer),
			}}
		}
		return nil
	})
	agent, repositoryProject, agentStart := f.repositoryAgent(t, agentGoal)

	// start_project starts the lead with the goal, the merge target and the registry's choice.
	started := f.fields(t, agentStart, "start-project")
	projectID, lead, branch := s1RepoText(started, "project_id"), s1RepoText(started, "lead_id"), s1RepoText(started, "branch")
	if projectID == "" || lead == "" || s1RepoText(started, "model_id") != s1RepoLeadModel || s1RepoText(started, "effort_id") != s1RepoLeadEffort {
		t.Fatalf("start_project answered %v, want the project, its lead and the registry's choice for a lead.", started)
	}
	project := f.project(t, projectID, "the project that the repository agent started", func(project *webv1.Project) bool {
		return project.GetStartedByAgentId() == agent
	})
	if project.GetKind() != webv1.ProjectKind_PROJECT_KIND_WORK || project.GetMergeTarget() != target ||
		project.GetBranch() != branch || branch != s1RepoBranch(project.GetName(), projectID) || project.GetLeadAgentId() != lead {
		t.Fatalf("The started project is %v, want a work project on %q with the answered branch and lead.", project, target)
	}
	leadStart, start := f.startAgentOf(t, lead)
	if openingGoal(start) != projectGoal || start.GetWorktreeBranch() != branch || start.GetWorktreeStartPoint() != target ||
		start.GetModelId() != s1RepoLeadModel || start.GetEffortId() != s1RepoLeadEffort ||
		start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD {
		t.Fatalf("The project's lead started with the goal %q from %q on %s at %s, want the project's goal, merge target and the registry's choice.",
			openingGoal(start), start.GetWorktreeStartPoint(), start.GetModelId(), start.GetEffortId())
	}
	if f.log.wait(t, sprintSixWait, "the lead in the watch", lead, func(*webv1.Agent) bool { return true }).GetStartedByAgentId() != agent {
		t.Fatal("The lead's record does not name the repository agent as the agent that started it.")
	}
	if f.leadWorktree(t, lead) == "" || sprintSevenGit(t, f.checkout, "rev-parse", branch) != targetHead {
		t.Fatal("The project's branch was not made from the head of its merge target.")
	}

	// A project lead reaches no other project.
	if workers, _ := f.fields(t, leadStart, "lead-list-workers")["workers"].([]any); len(workers) != 0 {
		t.Fatalf("The project lead's list_workers returned %v, want no project.", workers)
	}
	if kind := f.refusal(t, leadStart, lead, "lead-start-project", func(request *linkv1.CallToolRequest) bool {
		return request.GetStartProject() != nil
	}); kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_REPOSITORY_AGENT {
		t.Fatalf("A project lead's start_project was refused with %s, want NOT_A_REPOSITORY_AGENT.", kind)
	}

	// The lead finishes its turn, and the repository agent hears of it with the answer.
	f.notice(t, agent, lead, "the notice of the lead's finished turn", projectID, answer)

	f.writeArguments(t, agentStart, "read-arguments", map[string]any{"project_id": projectID})
	read := f.fields(t, agentStart, "read-project")
	if s1RepoText(read, "branch") != branch || s1RepoText(read, "merge_target") != target ||
		!strings.Contains(s1RepoText(read, "last_answer"), answer) || s1RepoText(read, "lead_state") != "idle" {
		t.Fatalf("read_project answered %v, want the idle lead with its branch, merge target and answer.", read)
	}
	projects, _ := f.fields(t, agentStart, "list-projects")["projects"].([]any)
	if len(projects) != 1 {
		t.Fatalf("list_projects returned %v, want the one work project and not the repository's own.", projects)
	}
	if summary, _ := projects[0].(map[string]any); s1RepoText(summary, "project_id") != projectID ||
		summary["started_by_caller"] != true || s1RepoText(summary, "branch") != branch {
		t.Fatalf("list_projects summarised the project as %v.", projects[0])
	}
	if projects[0].(map[string]any)["project_id"] == repositoryProject {
		t.Fatal("list_projects listed the repository's own project.")
	}
	if workers, _ := f.fields(t, agentStart, "list-workers")["workers"].([]any); slices.ContainsFunc(workers, func(entry any) bool {
		worker, _ := entry.(map[string]any)
		return s1RepoText(worker, "worker_id") == lead
	}) {
		t.Fatal("The repository agent's list_workers returned the project's lead.")
	}

	// message_project begins a turn of the lead, whose answer reaches the repository agent.
	bindings, _ := read["model_bindings"].([]any)
	var continuation map[string]any
	for _, entry := range bindings {
		binding, _ := entry.(map[string]any)
		if binding["recipient_agent_id"] == lead {
			continuation = binding
		}
	}
	if continuation == nil {
		t.Fatal("read_project did not return the lead's continuation binding.")
	}
	f.writeArguments(t, agentStart, "message-arguments", map[string]any{"project_id": projectID, "text": message, "continuation": continuation})
	f.fields(t, agentStart, "message-project")
	f.notice(t, agent, lead, "the notice of the lead's answer to the message", projectID, sprintSixAnswer+message)

	// stop_project stops the lead.
	f.writeArguments(t, agentStart, "stop-arguments", map[string]any{"project_id": projectID})
	f.fields(t, agentStart, "stop-project")
	f.log.wait(t, sprintSixWait, "the project's lead to stop", lead, lifecycleStopped)
	f.notice(t, agent, lead, "the notice of the lead's stop", projectID, "stopped.")
}
