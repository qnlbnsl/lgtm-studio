package linktest

import (
	"context"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The paired checks of agent profiles and workflows. They run the real server and the real runner
// against a real PostgreSQL. The stand-in harness calls Studio's tools through the real tool process.

type workflowsFixture struct {
	*partThreeBFixture
	flows lgtmv1connect.WorkflowServiceClient
}

func newWorkflowsFixture(t *testing.T) *workflowsFixture {
	t.Helper()
	return newWorkflowsWithLimit(t, 0)
}

func newWorkflowsWithLimit(t *testing.T, limit uint32) *workflowsFixture {
	t.Helper()
	f := &partThreeBFixture{partThreeAFixture: newPartThreeAWithOptions(t, lifecycleOptions{agentLimit: limit})}
	return &workflowsFixture{partThreeBFixture: f,
		flows: lgtmv1connect.NewWorkflowServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)}
}

func globalRef(kind webv1.DefinitionKind, id string) *webv1.DefinitionRef {
	return &webv1.DefinitionRef{Kind: kind, Scope: webv1.DefinitionScope_DEFINITION_SCOPE_GLOBAL, Id: id}
}

// save saves a definition over the version that the page read, 0 for the version in force of a wider
// scope or for none, as an editor does: it checks the draft and sends what it showed.
func (f *workflowsFixture) save(t *testing.T, ref *webv1.DefinitionRef, base uint32, p *webv1.AgentProfile, w *webv1.Workflow) (uint32, error) {
	t.Helper()
	m, check := &webv1.SaveDefinitionRequest{Ref: ref}, &webv1.CheckDefinitionRequest{Ref: ref}
	if p != nil {
		m.Definition, check.Definition = &webv1.SaveDefinitionRequest_Profile{Profile: p}, &webv1.CheckDefinitionRequest_Profile{Profile: p}
	} else {
		m.Definition, check.Definition = &webv1.SaveDefinitionRequest_Workflow{Workflow: w}, &webv1.CheckDefinitionRequest_Workflow{Workflow: w}
	}
	if base > 0 {
		reply, err := f.flows.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref, Version: &base}))
		if err != nil {
			t.Fatal(err)
		}
		m.Base, m.BaseSha256 = &webv1.DefinitionVersionRef{Ref: ref, Version: base}, reply.Msg.GetVersion().GetSha256()
	} else {
		list, err := f.flows.ListDefinitions(t.Context(), connect.NewRequest(&webv1.ListDefinitionsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range list.Msg.GetEntries() {
			if e.GetRef().GetKind() == ref.GetKind() && e.GetRef().GetId() == ref.GetId() && e.GetRef().GetScope() < ref.GetScope() && e.GetCurrent() != nil &&
				(m.Base == nil || e.GetRef().GetScope() == webv1.DefinitionScope_DEFINITION_SCOPE_GLOBAL) {
				m.Base, m.BaseSha256 = &webv1.DefinitionVersionRef{Ref: e.GetRef(), Version: e.GetCurrent().GetVersion()}, e.GetCurrent().GetSha256()
			}
		}
	}
	shown, err := f.flows.CheckDefinition(t.Context(), connect.NewRequest(check))
	if err != nil {
		return 0, err
	}
	m.FilesSha256 = shown.Msg.GetFilesSha256()
	reply, err := f.flows.SaveDefinition(t.Context(), partThreeBKeyed(m))
	if err != nil {
		return 0, err
	}
	return reply.Msg.GetVersion(), nil
}

// saveProfile stores a new version of a global profile, as the profile editor does.
func (f *workflowsFixture) saveProfile(t *testing.T, base uint32, p *webv1.AgentProfile) {
	t.Helper()
	if _, err := f.save(t, globalRef(webv1.DefinitionKind_DEFINITION_KIND_AGENT, p.GetId()), base, p, nil); err != nil {
		t.Fatalf("The profile %s was refused: %v", p.GetId(), err)
	}
}

// saveWorkflow stores a new version of a global workflow, as the workflow editor does.
func (f *workflowsFixture) saveWorkflow(t *testing.T, base uint32, w *webv1.Workflow) {
	t.Helper()
	w.Version = 1
	if _, err := f.save(t, globalRef(webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW, w.GetId()), base, nil, w); err != nil {
		t.Fatalf("The workflow %s was refused: %v", w.GetId(), err)
	}
}

// decide sends the owner's decision. An approval and a rejection name what the page of the version shows.
func (f *workflowsFixture) decide(t *testing.T, ref *webv1.DefinitionRef, version uint32, decision webv1.DefinitionDecision) {
	t.Helper()
	request := &webv1.DecideDefinitionRequest{Ref: ref, Version: version, Decision: decision}
	if decision == webv1.DefinitionDecision_DEFINITION_DECISION_APPROVE || decision == webv1.DefinitionDecision_DEFINITION_DECISION_REJECT {
		shown, err := f.flows.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref, Version: &version}))
		if err != nil {
			t.Fatal(err)
		}
		request.Replaces = shown.Msg.GetVersion().GetReplaces()
	}
	if _, err := f.flows.DecideDefinition(t.Context(), partThreeBKeyed(request)); err != nil {
		t.Fatalf("The decision %s of %s was refused: %v", decision, ref.GetId(), err)
	}
}

// create starts a project with a workflow. A project without a repository names none.
func (f *workflowsFixture) create(t *testing.T, workflowID, goal string, withRepository bool) *webv1.CreateProjectResponse {
	t.Helper()
	f.waitChoice(t)
	var reply *webv1.CreateProjectResponse
	waitFor(t, sprintSixWait, "the machine to accept the project", func() bool {
		msg := &webv1.CreateProjectRequest{RunnerId: f.id, Goal: goal, Harness: "claude", SignInId: &f.claudeAccount,
			WorkflowId: workflowID, WithoutRepository: !withRepository}
		if withRepository {
			msg.RepositoryId = f.repositoryID
		}
		res, err := f.projects.CreateProject(t.Context(), partThreeBKeyed(msg))
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil {
			t.Fatalf("CreateProject refused the project: %v", err)
		}
		reply = res.Msg
		return true
	})
	return reply
}

// runOf reads the newest run of a project as the run view shows it.
func (f *workflowsFixture) runOf(t *testing.T, projectID string) *webv1.WorkflowRun {
	t.Helper()
	runs := partThreeASnapshot(t, "workflow run", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchWorkflowRunResponse], error) {
		return f.flows.WatchWorkflowRun(ctx, connect.NewRequest(&webv1.WatchWorkflowRunRequest{ProjectId: projectID}))
	}).GetAll().GetRuns()
	if len(runs) != 1 {
		t.Fatalf("The run view shows %d runs, want the newest one.", len(runs))
	}
	return runs[0]
}

// waitRun waits until the run view shows what the case needs.
func (f *workflowsFixture) waitRun(t *testing.T, projectID, what string, ready func(*webv1.WorkflowRun) bool) *webv1.WorkflowRun {
	t.Helper()
	var run *webv1.WorkflowRun
	defer func() {
		if t.Failed() {
			t.Logf("The newest run is %v.\nIts starts: %s\nIts agents: %s", run,
				scalar[string](t, f.db, "SELECT coalesce(string_agg(work || ' ' || state || ' ' || reason, '; '), '') FROM workflow_queued_starts"),
				scalar[string](t, f.db, "SELECT coalesce(string_agg(id || ' ' || role || ' ' || state || ' ' || holds_folder || ' ' || coalesce(failure_reason, ''), '; '), '') FROM agents"))
		}
	}()
	waitFor(t, sprintSixWait, what, func() bool {
		run = f.runOf(t, projectID)
		return ready(run)
	})
	return run
}

func runStep(run *webv1.WorkflowRun, id string) *webv1.WorkflowRunStep {
	for _, step := range run.GetSteps() {
		if step.GetId() == id {
			return step
		}
	}
	return nil
}

func returnResult(name, text string) sprintSevenAction {
	return sevenCall(sprintSevenCall{Tool: "return_result", Result: name, Arguments: map[string]any{"result": text}})
}

func ownPlace(id, profile string, more func(*webv1.WorkflowAgent)) *webv1.WorkflowAgent {
	place := &webv1.WorkflowAgent{Id: id, Profile: profile, Folder: webv1.AgentFolder_AGENT_FOLDER_OWN,
		Work: webv1.AgentWork_AGENT_WORK_BUILD, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND}
	if more != nil {
		more(place)
	}
	return place
}

// A project without a repository has one writer. It works in a private folder of the machine,
// returns its result and ends the run. Nothing else is asked for: no test, no review and no decision
// of the owner. A second result changes nothing.
func TestWorkflowOneWriterWithoutARepository(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.plan7 = func(n int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if n == 0 {
			config.Turns = [][]sprintSevenAction{{{Where: "where"}, returnResult("first", "The note is in note.txt."),
				returnResult("second", "Another result."), sevenText("the writer is done")}}
		}
		return config
	}
	project := f.create(t, "one-writer", "Write a note about the garden", false)
	first, _ := f.startAgentOf(t, project.GetLeadAgentId())
	if record := f.record(t, first, "first"); !record.succeeded() {
		t.Fatalf("The writer's result was refused: %s %s", record.Result, record.Error)
	}
	run := f.waitRun(t, project.GetProjectId(), "the run to finish", func(run *webv1.WorkflowRun) bool {
		return run.GetState() == webv1.WorkflowRunState_WORKFLOW_RUN_STATE_FINISHED
	})
	step := runStep(run, "write")
	if len(run.GetSteps()) != 1 || step.GetAttempt() != 1 || step.GetResult() != "The note is in note.txt." || len(run.GetQueue()) != 0 {
		t.Fatalf("The finished run shows %v.", run)
	}
	writer, start := f.startAgentOf(t, project.GetLeadAgentId())
	f.succeeded(t, writer, "first")
	if kind := f.refused(t, writer, project.GetLeadAgentId(), "second", func(r *linkv1.CallToolRequest) bool {
		return r.GetReturnResult().GetResult() == "Another result."
	}); kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_STEP_NOT_CURRENT && kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED {
		t.Fatalf("The second result was refused as %s.", kind)
	}
	if want := []string{"return_result", "save_handoff", "submit_session_report"}; !slices.Equal(slices.Sorted(slices.Values(start.GetTools())), want) {
		t.Fatalf("The writer got the tools %q, want %q.", start.GetTools(), want)
	}
	where := f.where(t, writer, "where")
	if where.Error != "" || !strings.HasPrefix(where.Branch, "lgtm/") || where.Branch != start.GetWorktreeBranch() {
		t.Fatalf("The writer worked in %+v, want its own branch in the private folder.", where)
	}
	for _, table := range []string{"requests", "test_runs", "review_rounds", "project_merges"} {
		if n := scalar[int](t, f.db, "SELECT count(*) FROM "+table); n != 0 {
			t.Errorf("The run left %d rows in %s, want none.", n, table)
		}
	}
	if n := scalar[int](t, f.db, "SELECT count(*) FROM agents"); n != 1 {
		t.Errorf("The project had %d agents, want the writer alone.", n)
	}
	shown := waitForProject(t, f, project.GetProjectId())
	if !shown.GetWithoutRepository() || shown.GetWorkflowId() != "one-writer" {
		t.Fatalf("The project shows no repository %t and the workflow %q.", shown.GetWithoutRepository(), shown.GetWorkflowId())
	}
	private := scalar[string](t, f.db, "SELECT string_agg(id, ' ') FROM repositories WHERE scratch")
	if shown.GetRepositoryId() != "" || shown.GetFolderId() != "" {
		t.Fatalf("The project shows the row %q and the folder %q of its private folder.", shown.GetRepositoryId(), shown.GetFolderId())
	}
	repositories := partThreeASnapshot(t, "repositories", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchRepositoriesResponse], error) {
		return f.projects.WatchRepositories(ctx, connect.NewRequest(&webv1.WatchRepositoriesRequest{}))
	}).GetAll().GetRepositories()
	if slices.ContainsFunc(repositories, func(r *webv1.Repository) bool { return r.GetId() == private }) {
		t.Fatal("The list of repositories shows the private folder of the project.")
	}
}

func waitForProject(t *testing.T, f *workflowsFixture, id string) *webv1.Project {
	t.Helper()
	projects := partThreeASnapshot(t, "projects", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchProjectsResponse], error) {
		return f.projects.WatchProjects(ctx, connect.NewRequest(&webv1.WatchProjectsRequest{}))
	}).GetAll().GetProjects()
	for _, project := range projects {
		if project.GetId() == id {
			return project
		}
	}
	t.Fatal("The project is not in the list of projects.")
	return nil
}

// One custom profile, which is named like a lead, works under two workflows. The first workflow lets
// it start a helper and accept a step. The second one lets it do neither. The same calls therefore
// succeed in one project and are refused in the other. The word lead in its name and label, and a
// forged role in a call, change nothing. The profile has the tools and the folder that a shipped
// profile would have.
func TestWorkflowDecidesWhatOneProfileMayDo(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	const both = "project-lead"
	f.saveProfile(t, 0, &webv1.AgentProfile{Id: both, Name: "Project lead", Purpose: "Does what its place says", Label: "Lead",
		Prompt:      "You are the custom profile of this test.",
		Tools:       []string{"start_worker", "return_result", "decide_step", "move_project", "ask_owner"},
		Permissions: []string{"repository.read", "repository.write", "agents.start", "result.return", "step.decide", "project.define", "owner.ask"}})
	steps := func(second string) []*webv1.WorkflowStep {
		return []*webv1.WorkflowStep{
			{Id: "do", Name: "Do", Agent: "main", Instructions: "Do the work."},
			{Id: "check", Name: "Check", Agent: second, Decision: true, After: []string{"do"}, Instructions: "Accept the result or refuse it."},
		}
	}
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "wide", Name: "Wide", AgentLimit: 4, Steps: steps("judge"), Agents: []*webv1.WorkflowAgent{
		ownPlace("main", both, func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} }),
		ownPlace("helper", both, nil),
		ownPlace("judge", both, func(a *webv1.WorkflowAgent) { a.Approves = []string{"check"} }),
	}})
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "narrow", Name: "Narrow", AgentLimit: 4, Agents: []*webv1.WorkflowAgent{ownPlace("main", both, nil)},
		Steps: steps("")})
	helperTask := sprintSevenStartArguments("builder", "Help the main agent.", map[string]any{"agent": "helper"})
	forged := sprintSevenStartArguments("team_lead", "Lead a team that the workflow does not have.", nil)
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch {
		case strings.Contains(start.GetGoal(), "Your step is Do."):
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "helper", Arguments: helperTask}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "forged", Arguments: forged}),
				sevenCall(sprintSevenCall{Tool: "decide_step", Result: "own", Arguments: map[string]any{"approved": true}}),
				sevenCall(sprintSevenCall{Tool: "move_project", Result: "move", Arguments: map[string]any{"to_phase_id": "build"}}),
				sevenWait("go"), returnResult("done", "The work is done."),
			}}
		case strings.Contains(start.GetGoal(), "Your step is Check."):
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "helper", Arguments: helperTask}),
				sevenCall(sprintSevenCall{Tool: "decide_step", Result: "accepted", Arguments: map[string]any{"approved": true}}),
			}}
		}
		return config
	}
	refused := func(startID, agentID, name string, want linkv1.ToolRefusalKind) {
		t.Helper()
		record := f.record(t, startID, name)
		if !record.refused() {
			t.Fatalf("The call %s was not refused: %s", name, record.Result)
		}
		var kind linkv1.ToolRefusalKind
		sentence := record.text()
		for _, call := range f.relay.sideCalls() {
			request, ok := call.request.(*linkv1.CallToolRequest)
			reply, answered := call.reply.(*linkv1.CallToolResponse)
			if ok && answered && request.GetAgentId() == agentID && strings.Contains(sentence, reply.GetRefusal().GetSentence()) && reply.GetRefusal() != nil {
				kind = reply.GetRefusal().GetKind()
			}
		}
		if kind != want {
			t.Errorf("The call %s was refused as %s with %q, want %s.", name, kind, sentence, want)
		}
	}
	const notAssigned = linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED

	wide := f.create(t, "wide", "The wide project", true)
	wideStart, command := f.startAgentOf(t, wide.GetLeadAgentId())
	helper := partThreeAText(f.succeeded(t, wideStart, "helper"), "worker_id")
	refused(wideStart, wide.GetLeadAgentId(), "forged", notAssigned)
	refused(wideStart, wide.GetLeadAgentId(), "own", notAssigned)
	// The workflow has no phases, so nobody can move the project.
	refused(wideStart, wide.GetLeadAgentId(), "move", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MOVE_UNKNOWN)
	if len(command.GetTools()) != 5 || command.GetPermissionLevel() == linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		t.Fatalf("The custom profile started with the tools %q at %s.", command.GetTools(), command.GetPermissionLevel())
	}
	_, helperCommand := f.startAgentOf(t, helper)
	if !slices.Equal(helperCommand.GetTools(), command.GetTools()) || helperCommand.WorktreeBranch == nil {
		t.Fatalf("The helper of the same profile got the tools %q and the branch %q.", helperCommand.GetTools(), helperCommand.GetWorktreeBranch())
	}
	prompt := f.instructionsOf(t, wide.GetLeadAgentId())
	if !strings.Contains(prompt, "You are the custom profile of this test.") {
		t.Fatalf("The agent did not get the prompt of its profile: %q", prompt)
	}
	f.release(t, wideStart, "go")
	run := f.waitRun(t, wide.GetProjectId(), "the wide run to finish", func(run *webv1.WorkflowRun) bool {
		return run.GetState() == webv1.WorkflowRunState_WORKFLOW_RUN_STATE_FINISHED
	})
	judge := runStep(run, "check").GetAgentId()
	judgeStart, _ := f.startAgentOf(t, judge)
	refused(judgeStart, judge, "helper", notAssigned)

	narrow := f.create(t, "narrow", "The narrow project", true)
	narrowStart, narrowCommand := f.startAgentOf(t, narrow.GetLeadAgentId())
	for _, name := range []string{"helper", "forged", "own"} {
		refused(narrowStart, narrow.GetLeadAgentId(), name, notAssigned)
	}
	if !slices.Equal(narrowCommand.GetTools(), command.GetTools()) {
		t.Fatalf("The profile got the tools %q in the narrow project and %q in the wide one.", narrowCommand.GetTools(), command.GetTools())
	}
	if n := scalar[int](t, f.db, "SELECT count(*) FROM agents WHERE project_id = $1", narrow.GetProjectId()); n != 1 {
		t.Fatalf("The narrow project has %d agents, want one.", n)
	}
}

// instructionsOf returns the instructions that the server stored for the newest start of an agent.
func (f *workflowsFixture) instructionsOf(t *testing.T, agentID string) string {
	t.Helper()
	return scalar[string](t, f.db, "SELECT coalesce((SELECT text FROM role_instructions WHERE agent_id = $1 LIMIT 1), '')", agentID)
}
