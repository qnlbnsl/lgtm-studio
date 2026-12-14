package linktest

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// teamBranchPattern is the branch that the server chooses for a team lead.
var teamBranchPattern = regexp.MustCompile(`^lgtm/team-1-[0-9a-z]{6}$`)

// The check LB4 of sprint B without the browser: the project lead starts a team lead for a sprint,
// the team lead runs its own builder from its own commit, a team lead cannot start a team lead, the
// notices go up one level each, and WatchTeams shows both teams. The Team page belongs to the
// website item s1-loop-B-W2.
//
// The case starts a server, a client, a project lead, a team lead and a builder, so it takes longer
// than 20 seconds on a loaded host; it waits for no limit of the product.
func TestPartThreeBTeamLead(t *testing.T) {
	f := newPartThreeBFixture(t)
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenWait(partThreeAAgreed),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Parser", "goal": "Parse the language."}}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "team-started", ArgumentsFile: "start-team"}),
				sevenText("the project lead started a team lead"),
			}}
		case 1:
			// The team lead reports its worktree, waits for the check's commit in it, starts a
			// builder, and tries to start a team lead of its own.
			config.Turns = [][]sprintSevenAction{{
				{Where: "team-where"},
				sevenWait("committed"),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "builder-started", Arguments: sprintSevenStartArguments(
					"builder", "Build the lexer of team 1.", nil)}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "nested", ArgumentsFile: "nested-arguments"}),
				sevenWait("builder-done"),
				sevenText("the team lead ran its builder"),
			}}
		case 2:
			config.Turns = [][]sprintSevenAction{{{Where: "builder-where"}, sevenText("the builder saw its worktree")}}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, "part three b team lead goal")
	f.agree(t, project, leadStart)
	sprintID := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
	f.writeArguments(t, leadStart, "start-team", map[string]any{"role": "team_lead", "sprint_id": sprintID,
		"work_area": "backend", "task": "Lead the parser's sprint."})

	// LB4. The team lead starts with the tools of a lead, in a worktree of its own on the server's
	// team branch, and its first message is the sprint's brief with the project lead's words.
	teamLead := partThreeAText(f.succeeded(t, leadStart, "team-started"), "worker_id")
	teamStart, start := f.startAgentOf(t, teamLead)
	if start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD || !teamBranchPattern.MatchString(start.GetWorktreeBranch()) {
		t.Fatalf("The team lead's start offered %s on the branch %q, want the tools of a lead on a branch lgtm/team-1-.",
			start.GetToolSet(), start.GetWorktreeBranch())
	}
	f.waitPrompt(t, teamStart, "the team lead's first message with its sprint", "Parser", "Lead the parser's sprint.")
	teamWhere := f.where(t, teamStart, "team-where")
	teamFolder := sprintSevenRealPath(t, teamWhere.Folder)
	if teamWhere.Error != "" || teamWhere.Branch != start.GetWorktreeBranch() || teamFolder == sprintSevenRealPath(t, f.checkout) {
		t.Fatal("The team lead did not run in a worktree of its own on its team branch.")
	}

	// LB4. The team lead commits in its worktree, and the builder that it starts works in a worktree
	// made from that commit.
	if os.WriteFile(filepath.Join(teamFolder, "team.txt"), []byte("the team's work\n"), 0o600) != nil {
		t.Fatal("Could not write the team lead's file.")
	}
	teamCommit := sprintNineCommit(t, teamFolder, "The team lead's work")
	f.release(t, teamStart, "committed")
	builder := partThreeAText(f.succeeded(t, teamStart, "builder-started"), "worker_id")
	builderStart, builderCommand := f.startAgentOf(t, builder)
	if sprintSevenRealPath(t, builderCommand.GetResolvedPath()) != teamFolder {
		t.Fatal("The builder's start did not name the team lead's worktree as its lead's folder.")
	}
	builderWhere := f.where(t, builderStart, "builder-where")
	if builderWhere.Error != "" || builderWhere.Head != teamCommit || builderWhere.Branch != builderCommand.GetWorktreeBranch() ||
		sprintSevenRealPath(t, builderWhere.Folder) == teamFolder {
		t.Fatalf("The builder's worktree holds %s on %q, want its own branch at the team lead's commit %s.",
			builderWhere.Head, builderWhere.Branch, teamCommit)
	}

	// LB4. The team lead's start_worker with the role team lead is refused.
	f.writeArguments(t, teamStart, "nested-arguments", map[string]any{"role": "team_lead", "sprint_id": sprintID, "work_area": "backend"})
	f.refusedWith(t, teamStart, teamLead, "nested", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD,
		func(request *linkv1.CallToolRequest) bool {
			return request.GetStartWorker().GetRole() == linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD
		})

	// LB4. The builder's notice reaches the team lead, and the team lead's notice reaches the project
	// lead.
	f.noticeWith(t, teamLead, builder, "the notice of the builder's turn in the team lead's thread", "finished its turn")
	f.release(t, teamStart, "builder-done")
	f.noticeWith(t, lead, teamLead, "the notice of the team lead's turn in the project lead's thread", "finished its turn")
	if slices.ContainsFunc(f.thread(t, lead), func(item *webv1.ThreadItem) bool {
		return item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_NOTICE && item.GetOriginAgentId() == builder
	}) {
		t.Fatal("The builder's notice reached the project lead, not only its team lead.")
	}

	// LB4. WatchTeams shows the project lead's team and Team 1 with its lead, branch and sprint. The
	// sprint and the builder belong to Team 1.
	teams := f.teams(t, project)
	if len(teams) != 2 || teams[0].GetLeadAgentId() != lead || teams[0].GetName() == "" ||
		teams[1].GetName() != "Team 1" || teams[1].GetLeadAgentId() != teamLead || teams[1].GetBranch() != start.GetWorktreeBranch() ||
		!slices.Contains(teams[1].GetSprintIds(), sprintID) {
		t.Fatalf("WatchTeams showed %v, want the project lead's team and Team 1 with its lead, branch and sprint.", teams)
	}
	if sprint := f.sprint(t, project, sprintID); sprint.GetTeamId() != teams[1].GetId() {
		t.Fatal("WatchSprints did not show the sprint in Team 1.")
	}
	if agent := f.log.latest(builder); agent.GetTeamId() != teams[1].GetId() {
		t.Fatal("The watch of agents did not show the builder in Team 1.")
	}
}
