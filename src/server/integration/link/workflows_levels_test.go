package linktest

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

const (
	readOnly    = webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	ownerLevel  = webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
	startsReads = linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	startsOwner = linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
)

// limited returns the profile of an agent that has only the given permissions.
func limited(id string, permissions ...string) *webv1.AgentProfile {
	profile := starterProfile(id, "Do your step.")
	profile.Permissions = permissions
	return profile
}

func readsOnly(id string) *webv1.AgentProfile {
	return limited(id, "repository.read", "agents.start", "result.return")
}

func resultsFrom(places ...string) func(*webv1.WorkflowAgent) {
	return func(a *webv1.WorkflowAgent) { a.ResultsFrom = places }
}

// levelRequest asks for a project in the fixture's repository at a level.
func (f *workflowsFixture) levelRequest(workflowID string, level webv1.PermissionLevel) *webv1.CreateProjectRequest {
	return &webv1.CreateProjectRequest{RunnerId: f.id, RepositoryId: f.repositoryID, Goal: "Go", Harness: "claude", SignInId: &f.claudeAccount,
		WorkflowId: workflowID, PermissionLevel: &level}
}

func (f *workflowsFixture) atLevel(t *testing.T, workflowID string, level webv1.PermissionLevel) *webv1.CreateProjectResponse {
	t.Helper()
	f.waitChoice(t)
	reply, err := f.projects.CreateProject(t.Context(), partThreeBKeyed(f.levelRequest(workflowID, level)))
	if err != nil {
		t.Fatalf("CreateProject refused the project: %v", err)
	}
	return reply.Msg
}

func (f *workflowsFixture) setLevel(t *testing.T, agentID string, level webv1.PermissionLevel) error {
	t.Helper()
	_, err := f.agents.SetAgentLevel(t.Context(), partThreeBKeyed(&webv1.SetAgentLevelRequest{AgentId: agentID, Level: level}))
	return err
}

// A writer works after an agent that cannot read the repository. It gets that agent's result, and it
// starts from the newest work in the project's repository, because the private folder is another one.
func TestWorkflowWriterAfterAPrivateAgent(t *testing.T) {
	t.Parallel()
	for _, reads := range []string{"thinker", "main"} {
		for name, withRepository := range map[string]bool{"a repository": true, "no repository": false} {
			t.Run(reads+" with "+name, func(t *testing.T) {
				t.Parallel()
				f := newWorkflowsFixture(t)
				f.saveProfile(t, 0, limited("blind", "agents.start", "result.return"))
				f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
				f.saveWorkflow(t, 0, &webv1.Workflow{Id: "steps", Name: "Steps", AgentLimit: 6, Agents: []*webv1.WorkflowAgent{
					ownPlace("main", "starter", nil), ownPlace("thinker", "blind", resultsFrom("main")), ownPlace("writer", "starter", resultsFrom(reads))},
					Steps: append(oneStep("main"), &webv1.WorkflowStep{Id: "think", Name: "Think", Agent: "thinker", After: []string{"do"}, Instructions: "Think."},
						&webv1.WorkflowStep{Id: "write", Name: "Write", Agent: "writer", After: []string{"think", "do"}, Instructions: "Write."})})
				f.stepTurns(map[string][]sprintSevenAction{"Do": {returnResult("r", "The result of main."), sevenWait("end")},
					"Think": {returnResult("r", "The result of thinker."), sevenWait("end")}, "Write": {{Where: "where"}, returnResult("r", "Written."), sevenWait("end")}})
				project := f.create(t, "steps", "Go", withRepository)
				run := f.waitRun(t, project.GetProjectId(), "the end", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
				start, command := f.startAgentOf(t, runStep(run, "write").GetAgentId())
				if !strings.Contains(command.GetGoal(), "The result of "+reads+".") {
					t.Fatalf("The writer got no result of %s: %q", reads, command.GetGoal())
				}
				if thinker := scalar[string](t, f.db, "SELECT branch FROM agents WHERE id = $1", runStep(run, "think").GetAgentId()); command.GetWorktreeStartPoint() == thinker {
					t.Fatal("The writer starts from the branch of the private folder.")
				}
				if folder := f.where(t, start, "where").Folder; withRepository && fileText(folder+"/subfolder/tracked") == "missing" {
					t.Fatal("The writer does not see the files of the repository.")
				}
			})
		}
	}
}

// The level that the owner chooses is the most that an agent of the run gets. A planner whose profile
// only reads runs read-only, and the later writer and a writing helper of the planner run at the
// owner's level. The owner cannot give the planner more than its profile, and a lower level of the
// planner lowers what it passes on.
func TestWorkflowReadOnlyPlannerThenWriter(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, readsOnly("planner"))
	f.saveProfile(t, 0, starterProfile("starter", "Write."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "plan", Name: "Plan", AgentLimit: 6, Agents: []*webv1.WorkflowAgent{
		ownPlace("main", "planner", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper", "scout"} }),
		ownPlace("helper", "starter", nil), ownPlace("scout", "planner", nil), ownPlace("writer", "starter", resultsFrom("main"))},
		Steps: append(oneStep("main"), &webv1.WorkflowStep{Id: "write", Name: "Write", Agent: "writer", After: []string{"do"}, Instructions: "Write.",
			Requires: []*webv1.WorkflowRequirement{{Action: "repository.write"}}})})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {helperStart("helper", "Help"),
		sevenCall(sprintSevenCall{Tool: "start_worker", Result: "scout", Arguments: sprintSevenStartArguments("builder", "Look", map[string]any{"agent": "scout"})}),
		sevenWait("plan"), returnResult("r", "The plan."), sevenWait("end")}, "Write": {sevenWait("end")}, "Help": {sevenWait("end")}, "Look": {sevenWait("end")}})

	f.waitChoice(t)
	_, err := f.projects.CreateProject(t.Context(), partThreeBKeyed(f.levelRequest("plan", readOnly)))
	if err == nil || !strings.Contains(err.Error(), "The step Write cannot begin: it needs repository.write, and the level of the project is read-only. The owner can choose a higher level") {
		t.Fatalf("A read-only project whose later step writes was answered with %v.", err)
	}
	if n := scalar[int](t, f.db, "SELECT count(*) FROM projects"); n != 0 {
		t.Fatalf("The refused project left %d projects.", n)
	}

	project := f.atLevel(t, "plan", ownerLevel)
	planner := project.GetLeadAgentId()
	start, command := f.startAgentOf(t, planner)
	if command.GetPermissionLevel() != startsReads {
		t.Fatalf("The planner starts at %s.", command.GetPermissionLevel())
	}
	for name, want := range map[string]linkv1.PermissionLevel{"helper": startsOwner, "scout": startsReads} {
		id := partThreeAText(f.succeeded(t, start, name), "worker_id")
		if _, command := f.startAgentOf(t, id); command.GetPermissionLevel() != want {
			t.Fatalf("The %s of the planner starts at %s, want %s.", name, command.GetPermissionLevel(), want)
		}
	}
	f.release(t, start, "plan")
	run := f.waitRun(t, project.GetProjectId(), "the writer", stepIs("write", stepWorking, 1))
	writer := runStep(run, "write").GetAgentId()
	if _, command := f.startAgentOf(t, writer); command.GetPermissionLevel() != startsOwner {
		t.Fatalf("The writer starts at %s, want the owner's level.", command.GetPermissionLevel())
	}
	f.waitAgent(t, writer, webv1.AgentState_AGENT_STATE_WORKING)

	if err := f.setLevel(t, planner, ownerLevel); err == nil {
		t.Fatal("The planner got a level that its profile does not permit.")
	}
	level := func(id string) webv1.PermissionLevel {
		return scalar[webv1.PermissionLevel](t, f.db, "SELECT permission_level FROM agents WHERE id = $1", id)
	}
	if err := f.setLevel(t, writer, readOnly); err != nil {
		t.Fatal(err)
	}
	waitFor(t, sprintSixWait, "the lower level of the writer", func() bool { return level(writer) == readOnly })
	if err := f.setLevel(t, writer, ownerLevel); err != nil {
		t.Fatalf("The writer did not get the owner's level again: %v", err)
	}
	waitFor(t, sprintSixWait, "the higher level of the writer", func() bool { return level(writer) == ownerLevel })
	if err := f.setLevel(t, planner, readOnly); err != nil {
		t.Fatal(err)
	}
	waitFor(t, sprintSixWait, "the lower level of the writer under the planner", func() bool { return level(writer) == readOnly })
	if err := f.setLevel(t, writer, ownerLevel); err == nil {
		t.Fatal("The writer got more than the owner's new level.")
	}
}

// Another workflow is chosen for a stopped project. A first agent that only reads goes on read-only. A
// workflow whose first agent cannot read the repository, or whose step writes in a read-only project,
// is refused while the project keeps its workflow.
func TestWorkflowChosenForAnExistingProject(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, limited("blind", "agents.start", "result.return"))
	f.saveProfile(t, 0, readsOnly("planner"))
	f.saveProfile(t, 0, starterProfile("starter", "Write."))
	writes := oneStep("main")
	writes[0].Requires = []*webv1.WorkflowRequirement{{Action: "repository.write"}}
	for id, c := range map[string]struct {
		profile string
		steps   []*webv1.WorkflowStep
	}{"one": {"starter", oneStep("main")}, "reads": {"planner", oneStep("main")}, "private": {"blind", oneStep("main")}, "writes": {"starter", writes}} {
		f.saveWorkflow(t, 0, &webv1.Workflow{Id: id, Name: id, Steps: c.steps, Agents: []*webv1.WorkflowAgent{ownPlace("main", c.profile, nil)}})
	}
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.SessionID = "chosen-" + start.GetAgentId()
		config.Sessions = []string{config.SessionID}
		config.Turns = [][]sprintSevenAction{{sevenWait("end")}}
		return config
	}
	choose := func(project, workflow string) error {
		_, err := f.flows.ChooseWorkflow(t.Context(), partThreeBKeyed(&webv1.ChooseWorkflowRequest{
			Subject: &webv1.ChooseWorkflowRequest_ProjectId{ProjectId: project}, WorkflowId: workflow}))
		return err
	}
	stopped := func(level webv1.PermissionLevel) (project, lead, start string) {
		reply := f.atLevel(t, "one", level)
		lead = reply.GetLeadAgentId()
		start, _ = f.startAgentOf(t, lead)
		f.waitAgent(t, lead, webv1.AgentState_AGENT_STATE_WORKING)
		f.stopAgent(t, lead)
		f.log.wait(t, sprintSixWait, "the stop", lead, func(a *webv1.Agent) bool {
			return a.GetState() == webv1.AgentState_AGENT_STATE_STOPPED && a.GetCanResume()
		})
		return reply.GetProjectId(), lead, start
	}
	project, lead, first := stopped(ownerLevel)
	if err := choose(project, "private"); err == nil || !strings.Contains(err.Error(), "repository.read") {
		t.Fatalf("The workflow with a private first agent was answered with %v.", err)
	}
	if run := f.runOf(t, project); run.GetWorkflow().GetId() != "one" {
		t.Fatalf("The refused choice changed the workflow to %s.", run.GetWorkflow().GetId())
	}
	if err := choose(project, "reads"); err != nil {
		t.Fatal(err)
	}
	text := "Go on."
	if _, err := f.resume(t, lead, &text); err != nil {
		t.Fatalf("The project does not go on: %v", err)
	}
	var command *linkv1.StartAgent
	waitFor(t, sprintSixWait, "the new start", func() bool {
		var id string
		id, command = f.startAgentOf(t, lead)
		return id != first
	})
	if command.GetPermissionLevel() != startsReads {
		t.Fatalf("The planner goes on at %s.", command.GetPermissionLevel())
	}
	quiet, _, _ := stopped(readOnly)
	if err := choose(quiet, "writes"); err == nil || !strings.Contains(err.Error(), "the level of the project is read-only") {
		t.Fatalf("The workflow that writes was answered with %v in a read-only project.", err)
	}
}

// The owner limits the profile of the project chats. A chat starts at the read-only level when its
// profile may only read, and a chat that cannot start says why in the workflow's words.
func TestWorkflowLimitedProjectChat(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		permissions []string
		refusal     string
	}{
		"reads only": {[]string{"repository.read", "board.read"}, ""},
		"no reading": {[]string{"board.read"}, "lacks the permission repository.read"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			f.saveProfile(t, 0, starterProfile("starter", "Work."))
			f.saveProfile(t, 0, &webv1.AgentProfile{Id: "project-chat", Name: "Project chat", Purpose: "Talks", Label: "Chat", Prompt: "Talk.",
				Tools: []string{"list_tasks"}, Permissions: c.permissions})
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "one", Name: "One", Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)}})
			f.stepTurns(map[string][]sprintSevenAction{"Do": {sevenWait("end")}})
			project := f.atLevel(t, "one", ownerLevel)
			f.waitAgent(t, project.GetLeadAgentId(), webv1.AgentState_AGENT_STATE_WORKING)
			api := lgtmv1connect.NewChatServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
			reply, err := api.CreateChat(t.Context(), keyed(&webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_PROJECT, ProjectId: project.GetProjectId(), Text: "Hello"}))
			if c.refusal != "" {
				if err == nil || !strings.Contains(err.Error(), c.refusal) {
					t.Fatalf("The refused chat was answered with %v.", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, command := f.startAgentOf(t, reply.Msg.GetChat().GetAgentId()); command.GetPermissionLevel() != startsReads {
				t.Fatalf("The chat starts at %s.", command.GetPermissionLevel())
			}
		})
	}
}

// The owner lowers a lead that writes and raises it again. A team lead below it that only reads passes
// on the lower level meanwhile, and its given level again afterwards, without a change of its own.
func TestWorkflowLeadLoweredAndRaisedAgain(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, readsOnly("planner"))
	f.saveProfile(t, 0, starterProfile("starter", "Write."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "team", Name: "Team", AgentLimit: 8, Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{
		ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"left"} }),
		ownPlace("left", "planner", func(a *webv1.WorkflowAgent) { a.Starts = []string{"below"} }),
		ownPlace("below", "planner", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} }), ownPlace("helper", "starter", nil)}})
	start := func(result, place, role, task string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: "start_worker", Result: result, Arguments: sprintSevenStartArguments(role, task, map[string]any{"agent": place})})
	}
	turns := map[string][]sprintSevenAction{"Your step is Do.": {start("left", "left", "team_lead", "Lead the left part."), sevenWait("end")},
		"Lead the left part.":  {start("below", "below", "team_lead", "Lead the part below."), sevenWait("end")},
		"Lead the part below.": {sevenWait("lowered"), start("first", "helper", "builder", "Help first."), sevenWait("raised"), start("second", "helper", "builder", "Help again."), sevenWait("end")}}
	f.plan7 = func(_ int, id string, command *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Options = stageOneSessionOptions("claude")
		config.SessionID = "again-" + command.GetAgentId()
		config.Sessions = []string{config.SessionID}
		config.Turns = [][]sprintSevenAction{{sevenWait("end")}}
		for goal, turn := range turns {
			if strings.Contains(command.GetGoal(), goal) {
				config.Turns = [][]sprintSevenAction{turn}
			}
		}
		return config
	}
	main := f.atLevel(t, "team", ownerLevel).GetLeadAgentId()
	begun, _ := f.startAgentOf(t, main)
	leftStart, _ := f.startAgentOf(t, partThreeAText(f.succeeded(t, begun, "left"), "worker_id"))
	below, _ := f.startAgentOf(t, partThreeAText(f.succeeded(t, leftStart, "below"), "worker_id"))
	lead := func(level webv1.PermissionLevel) {
		t.Helper()
		if err := f.setLevel(t, main, level); err != nil {
			t.Fatal(err)
		}
		waitFor(t, sprintSixWait, "the level of the lead", func() bool {
			return scalar[webv1.PermissionLevel](t, f.db, "SELECT permission_level FROM agents WHERE id = $1", main) == level
		})
	}
	helper := func(mark, start string, want linkv1.PermissionLevel) string {
		t.Helper()
		f.release(t, below, mark)
		id := partThreeAText(f.succeeded(t, below, start), "worker_id")
		if _, command := f.startAgentOf(t, id); command.GetPermissionLevel() != want {
			t.Fatalf("After the lead was %s the helper three below it starts at %s, want %s.", mark, command.GetPermissionLevel(), want)
		}
		f.waitAgent(t, id, webv1.AgentState_AGENT_STATE_WORKING)
		return id
	}
	lead(readOnly)
	first := helper("lowered", "first", startsReads)
	if err := f.setLevel(t, first, ownerLevel); err == nil {
		t.Fatal("The helper got more than the lowered lead passes on.")
	}
	lead(ownerLevel)
	if err := f.setLevel(t, first, ownerLevel); err != nil {
		t.Fatalf("The owner cannot raise the helper with its leads: %v", err)
	}
	// The machine runs four agents, so the first helper gives its place to the second.
	f.stopAgent(t, first)
	f.waitAgent(t, first, webv1.AgentState_AGENT_STATE_STOPPED)
	helper("raised", "second", startsOwner)
}
