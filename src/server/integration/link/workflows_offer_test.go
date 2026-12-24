package linktest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

func (f *workflowsFixture) shareMap(t *testing.T, on bool) {
	t.Helper()
	client := lgtmv1connect.NewArchitectureServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := client.SetArchitectureMapForAgents(t.Context(), partThreeBKeyed(&webv1.SetArchitectureMapForAgentsRequest{RepositoryId: f.repositoryID, On: on})); err != nil {
		t.Fatal(err)
	}
}

// A profile with one tool of the map can use that tool.
func TestWorkflowOffersOneToolOfTheMap(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.shareMap(t, true)
	profile := starterProfile("mapper", "Inspect.")
	profile.Permissions, profile.Tools = append(profile.Permissions, "map.read"), []string{"return_result", "map_show"}
	f.saveProfile(t, 0, profile)
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "maps", Name: "Maps", Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{ownPlace("main", "mapper", nil)}})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {sevenCall(sprintSevenCall{Tool: "map_show", Result: "show", Arguments: map[string]any{"item": "subfolder/tracked"}}), sevenWait("end")}})
	project := f.create(t, "maps", "Inspect", true)
	start, command := f.startAgentOf(t, project.GetLeadAgentId())
	if want := []string{"return_result", "map_show"}; !slices.Equal(command.GetTools(), want) {
		t.Fatalf("The start offers %q, want %q.", command.GetTools(), want)
	}
	f.record(t, start, "show")
	if !slices.ContainsFunc(f.relay.sideCalls(), func(c sprintSevenSideCall) bool {
		call, ok := c.request.(*linkv1.CallToolRequest)
		return ok && call.GetArchitecture().GetLookup().GetKind() == linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_SHOW
	}) {
		t.Fatal("The offered tool map_show did not reach the server.")
	}
}

// A step that needs the map does not begin while the repository does not share its map. The refusal
// and the run name the step, the profile, the action, the target and who can change it.
func TestWorkflowBlocksAStepWithoutTheSharedMap(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	profile := starterProfile("cartographer", "Read the map.")
	profile.Tools, profile.Permissions = append(profile.Tools, "map_find"), append(profile.Permissions, "map.read")
	f.saveProfile(t, 0, profile)
	f.saveProfile(t, 0, starterProfile("starter", "Do the work."))
	needs := []*webv1.WorkflowRequirement{{Action: "map_find", Target: "project"}}
	first := oneStep("main")
	first[0].Requires = needs
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "map-first", Name: "Map first", Steps: first, Agents: []*webv1.WorkflowAgent{ownPlace("main", "cartographer", nil)}})
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "map-later", Name: "Map later", Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil), ownPlace("reader", "cartographer", nil)},
		Steps: append(oneStep("main"), &webv1.WorkflowStep{Id: "read", Name: "Read", Agent: "reader", After: []string{"do"}, Instructions: "Read the map.", Requires: needs})})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {returnResult("one", "Done."), sevenWait("end")}, "Read": {returnResult("one", "Done."), sevenWait("end")}})
	f.waitChoice(t)
	_, err := f.projects.CreateProject(t.Context(), partThreeBKeyed(&webv1.CreateProjectRequest{RunnerId: f.id, Goal: "Read", Harness: "claude", SignInId: &f.claudeAccount,
		WorkflowId: "map-first", RepositoryId: f.repositoryID}))
	named := func(text, step string) bool {
		for _, part := range []string{"The step " + step + " cannot begin", "Profile cartographer", "map_find", "project", "The owner can"} {
			if !strings.Contains(text, part) {
				return false
			}
		}
		return true
	}
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !named(err.Error(), "Do") {
		t.Fatalf("The first step without the shared map was answered with %v.", err)
	}
	project := f.create(t, "map-later", "Read later", true)
	run := f.waitRun(t, project.GetProjectId(), "the blocked step", stepIs("read", stepBlocked, 1))
	diagnostic := func(d *webv1.WorkflowDiagnostic) bool {
		return d.GetStepId() == "read" && d.GetProfileId() == "cartographer" && d.GetAction() == "map_find" && d.GetTarget() == "project" && d.GetResolver() == "the owner" && named(d.GetSentence(), "Read")
	}
	if !named(runStep(run, "read").GetResult(), "Read") || !slices.ContainsFunc(run.GetDiagnostics(), diagnostic) {
		t.Fatalf("The run shows %v.", run)
	}
	f.shareMap(t, true)
	if err := f.retryStep(t, run, "read", 1); err != nil {
		t.Fatal(err)
	}
	f.waitRun(t, project.GetProjectId(), "the end of the run", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
}

// The result of a step reaches the agents whose place may read it, and no other one.
func TestWorkflowGivesAResultToItsReaders(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Write."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "three", Name: "Three", Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil),
		ownPlace("reader", "starter", func(a *webv1.WorkflowAgent) { a.ResultsFrom = []string{"main"} }), ownPlace("other", "starter", nil)},
		Steps: append(oneStep("main"), &webv1.WorkflowStep{Id: "read", Name: "Read", Agent: "reader", After: []string{"do"}, Instructions: "Continue."},
			&webv1.WorkflowStep{Id: "other", Name: "Other", Agent: "other", After: []string{"do"}, Instructions: "Continue."})})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {returnResult("one", "first result marker"), sevenWait("end")}, "Read": {sevenWait("end")}, "Other": {sevenWait("end")}})
	project := f.create(t, "three", "Three steps", true)
	run := f.waitRun(t, project.GetProjectId(), "the later steps", func(run *webv1.WorkflowRun) bool {
		return runStep(run, "read").GetAgentId() != "" && runStep(run, "other").GetAgentId() != ""
	})
	branch := scalar[string](t, f.db, "SELECT branch FROM agents WHERE id = $1", project.GetLeadAgentId())
	for step, reads := range map[string]bool{"read": true, "other": false} {
		_, command := f.startAgentOf(t, runStep(run, step).GetAgentId())
		if got := strings.Contains(command.GetGoal(), "first result marker"); got != reads {
			t.Errorf("The message of the step %s carries the result: %t, want %t.", step, got, reads)
		}
		if got := command.GetWorktreeStartPoint() == branch; got != reads {
			t.Errorf("The agent of the step %s starts from the branch of the result: %t, want %t.", step, got, reads)
		}
	}
}

// A place may start another one and give it no board task. A start with a task is such an assignment.
func TestWorkflowStartWithATaskNeedsTheDelegation(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	shipped, err := f.flows.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{
		Ref: &webv1.DefinitionRef{Kind: webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW, Scope: webv1.DefinitionScope_DEFINITION_SCOPE_SHIPPED, Id: "build-loop"}}))
	if err != nil {
		t.Fatal(err)
	}
	flow := shipped.Msg.GetWorkflow()
	flow.Id, flow.Agents[0].DelegatesTo = "restricted", nil
	f.saveWorkflow(t, 0, flow)
	call := func(tool, result, arguments string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: tool, Result: result, ArgumentsFile: arguments})
	}
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{{sevenWait("end")}}
		if n == 0 {
			config.Turns = [][]sprintSevenAction{{sevenWait(partThreeAAgreed), partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{"name": "Parser", "goal": "Parse the language."}}),
				call("add_tasks", "added", "tasks"), call("move_sprint", "built", "to-build"), call("start_worker", "started", "start-a"), sevenWait("end")}}
		}
		return config
	}
	project := f.create(t, "restricted", "Parse", true)
	start, _ := f.startAgentOf(t, project.GetLeadAgentId())
	f.agree(t, project.GetProjectId(), start)
	sprint := partThreeAText(f.succeeded(t, start, "plan"), "sprint_id")
	f.writeArguments(t, start, "tasks", map[string]any{"sprint_id": sprint, "tasks": []any{partThreeATask("Lexer", "other", []string{"lexer.go"})}})
	task := partThreeATaskIDs(t, f.succeeded(t, start, "added"))["1.1"]
	f.writeArguments(t, start, "to-build", map[string]any{"sprint_id": sprint, "to_phase_id": "build"})
	f.succeeded(t, start, "built")
	f.writeArguments(t, start, "start-a", partThreeAStartOnTask(task))
	if reply := f.record(t, start, "started"); reply.succeeded() || !strings.Contains(reply.text(), "give a task to the agent builder") {
		t.Fatalf("The start with a task was answered with %s.", reply.text())
	}
	if n := scalar[int](t, f.db, "SELECT count(*) FROM tasks WHERE holder_agent_id IS NOT NULL"); n != 0 {
		t.Fatal("The task was assigned.")
	}
}

// An agent whose profile cannot read the repository gets an empty folder at the read-only level, and
// nobody raises that level. An agent that may change files keeps the choice of the owner.
func TestWorkflowProfileDecidesFolderAndLevel(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	blind := starterProfile("blind", "Think.")
	blind.Permissions = []string{"result.return"}
	f.saveProfile(t, 0, blind)
	f.saveProfile(t, 0, starterProfile("starter", "Start."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "pair", Name: "Pair", Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{
		ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} }), ownPlace("helper", "blind", nil)}})
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Options = stageOneSessionOptions("claude")
		config.Turns = [][]sprintSevenAction{{{Where: "where"}, sevenWait("end")}}
		if n == 0 {
			config.Turns = [][]sprintSevenAction{{helperStart("helper", "Think"), sevenWait("end")}}
		}
		return config
	}
	project := f.create(t, "pair", "A pair", true)
	lead := project.GetLeadAgentId()
	leadStart, _ := f.startAgentOf(t, lead)
	helper := partThreeAText(f.succeeded(t, leadStart, "helper"), "worker_id")
	start, command := f.startAgentOf(t, helper)
	if command.GetPermissionLevel() != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		t.Fatalf("The helper starts at %s.", command.GetPermissionLevel())
	}
	folder := f.where(t, start, "where").Folder
	if _, err := os.Stat(filepath.Join(folder, "subfolder", "tracked")); !os.IsNotExist(err) {
		t.Fatalf("The agent without permission to read the repository has its files: %v", err)
	}
	working := func(a *webv1.Agent) bool { return a.GetState() == webv1.AgentState_AGENT_STATE_WORKING }
	set := func(id string, level webv1.PermissionLevel) error {
		_, err := f.agents.SetAgentLevel(t.Context(), partThreeBKeyed(&webv1.SetAgentLevelRequest{AgentId: id, Level: level}))
		return err
	}
	if agent := f.log.wait(t, sprintSixWait, "the helper", helper, working); agent.GetHighestLevel() != webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		t.Fatalf("The screen may offer the helper up to %s.", agent.GetHighestLevel())
	}
	if err := set(helper, webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "repository.write") {
		t.Fatalf("The higher level of the helper was answered with %v.", err)
	}
	if agent := f.log.wait(t, sprintSixWait, "the lead", lead, working); agent.HighestLevel != 0 {
		t.Fatalf("The screen offers the lead only levels up to %s.", agent.GetHighestLevel())
	}
	if err := set(lead, webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING); err != nil {
		t.Fatalf("The level of the lead was refused: %v", err)
	}
}

// The whole approved prompt reaches the agent, together with the instructions of its step. A prompt
// or instructions that would not fit are refused when they are saved.
func TestWorkflowPromptReachesTheAgentWhole(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	fill := func(size int, end string) string { return strings.Repeat("a", size-len(end)) + end }
	profile := starterProfile("long", fill(28<<10, "END OF THE PROMPT"))
	f.saveProfile(t, 0, profile)
	steps := oneStep("main")
	steps[0].Instructions = fill(11<<10, "END OF THE STEP")
	flow := &webv1.Workflow{Id: "long", Name: "Long", Version: 1, Steps: steps, Agents: []*webv1.WorkflowAgent{ownPlace("main", "long", nil)}}
	f.saveWorkflow(t, 0, flow)
	f.stepTurns(nil)
	project := f.create(t, "long", "A long prompt", true)
	f.startAgentOf(t, project.GetLeadAgentId())
	if text := f.instructionsOf(t, project.GetLeadAgentId()); !strings.Contains(text, "END OF THE PROMPT") || !strings.Contains(text, "END OF THE STEP") {
		t.Fatal("The start lost the end of the prompt or of the step.")
	}
	profile.Prompt += "a"
	if _, err := f.flows.SaveDefinition(t.Context(), partThreeBKeyed(&webv1.SaveDefinitionRequest{BaseVersion: 1, Ref: globalRef(webv1.DefinitionKind_DEFINITION_KIND_AGENT, "long"),
		Definition: &webv1.SaveDefinitionRequest_Profile{Profile: profile}})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A prompt over the limit was answered with %v.", err)
	}
	steps[0].Instructions += "a"
	if _, err := f.flows.SaveDefinition(t.Context(), partThreeBKeyed(&webv1.SaveDefinitionRequest{BaseVersion: 1, Ref: globalRef(webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW, "long"),
		Definition: &webv1.SaveDefinitionRequest_Workflow{Workflow: flow}})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("Instructions over the limit were answered with %v.", err)
	}
}
