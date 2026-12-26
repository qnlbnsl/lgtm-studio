package linktest

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// stepTurns gives each start the turn of the step that its first message names.
func (f *workflowsFixture) stepTurns(turns map[string][]sprintSevenAction) {
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		for name, turn := range turns {
			if strings.Contains(start.GetGoal(), "Your step is "+name+".") {
				config.Turns = [][]sprintSevenAction{turn}
			}
		}
		return config
	}
}

// A profile that lacks what its step needs blocks that step alone. The editor names the step, the
// profile, the action and who can change it, and so does the run before any agent starts. A later
// version of the profile reaches the next run, and not the open one.
func TestWorkflowBlocksTheStepThatItsAgentCannotDo(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
	checker := starterProfile("checker", "Check the work.")
	f.saveProfile(t, 0, checker)
	flow := &webv1.Workflow{Id: "checked", Version: 1, Name: "Checked", AgentLimit: 5, Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil), ownPlace("check", "checker", nil), ownPlace("note", "starter", nil)},
		Steps: []*webv1.WorkflowStep{
			{Id: "do", Name: "Do", Agent: "main", Instructions: "Do the work."},
			{Id: "check", Name: "Check", Agent: "check", After: []string{"do"}, Instructions: "Run the tests.", Requires: []*webv1.WorkflowRequirement{{Action: "run_tests"}}},
			{Id: "note", Name: "Note", Agent: "note", After: []string{"do"}, Instructions: "Write a note."},
		}}
	diagnostic := func(d *webv1.WorkflowDiagnostic) bool {
		return d.GetStepId() == "check" && d.GetStepName() == "Check" && d.GetProfileId() == "checker" && d.GetAgent() == "check" &&
			d.GetAction() == "run_tests" && d.GetResolver() == "the owner" && strings.Contains(d.GetSentence(), "The step Check cannot begin")
	}
	check, err := f.flows.CheckDefinition(t.Context(), connect.NewRequest(&webv1.CheckDefinitionRequest{
		Ref: globalRef(webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW, "checked"), Definition: &webv1.CheckDefinitionRequest_Workflow{Workflow: flow}}))
	if err != nil || len(check.Msg.GetProblems()) != 0 || len(check.Msg.GetDiagnostics()) != 1 || !diagnostic(check.Msg.GetDiagnostics()[0]) {
		t.Fatalf("The editor's check answered %v, %v.", check, err)
	}
	f.saveWorkflow(t, 0, flow)
	f.stepTurns(map[string][]sprintSevenAction{"Do": {returnResult("done", "The work is done.")}, "Note": {returnResult("done", "The note is written.")},
		"Check": {returnResult("done", "The check passed.")}})
	first := f.create(t, "checked", "The first project", true)
	run := f.waitRun(t, first.GetProjectId(), "the blocked step beside the finished one", func(run *webv1.WorkflowRun) bool {
		return runStep(run, "check").GetState() == webv1.WorkflowStepState_WORKFLOW_STEP_STATE_BLOCKED && runStep(run, "note").GetState() == webv1.WorkflowStepState_WORKFLOW_STEP_STATE_DONE
	})
	if run.GetState() != webv1.WorkflowRunState_WORKFLOW_RUN_STATE_OPEN || !slices.ContainsFunc(run.GetDiagnostics(), diagnostic) || runStep(run, "check").GetAgentId() != "" {
		t.Fatalf("The run shows %v.", run)
	}
	agents := func(id string) int {
		return scalar[int](t, f.db, "SELECT count(*) FROM agents WHERE project_id=$1", id)
	}
	if n := agents(first.GetProjectId()); n != 2 {
		t.Fatalf("The project has %d agents, want none for the blocked step.", n)
	}

	able := proto.CloneOf(checker)
	able.Tools, able.Permissions = append(able.Tools, "run_tests"), append(able.Permissions, "tests.run")
	f.saveProfile(t, 1, able)
	retry := func(attempt uint32) error {
		_, err := f.flows.RetryStep(t.Context(), partThreeBKeyed(&webv1.RetryStepRequest{RunId: run.GetId(), StepId: "check", Attempt: attempt}))
		return err
	}
	if err := retry(1); err != nil {
		t.Fatalf("The blocked step could not begin again: %v", err)
	}
	f.waitRun(t, first.GetProjectId(), "the second attempt to be blocked by the pinned profile", func(run *webv1.WorkflowRun) bool {
		return runStep(run, "check").GetState() == webv1.WorkflowStepState_WORKFLOW_STEP_STATE_BLOCKED && runStep(run, "check").GetAttempt() == 2
	})
	// The same request again, late, starts nothing.
	if err := retry(1); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("A retry of an earlier attempt was answered with %v.", err)
	}
	second := f.create(t, "checked", "The second project", true)
	f.waitRun(t, second.GetProjectId(), "the next run to finish", func(run *webv1.WorkflowRun) bool {
		return run.GetState() == webv1.WorkflowRunState_WORKFLOW_RUN_STATE_FINISHED
	})
	if a, b := agents(first.GetProjectId()), agents(second.GetProjectId()); a != 2 || b != 3 {
		t.Fatalf("The projects have %d and %d agents, want 2 and 3.", a, b)
	}
}

// A refused result is done again by a new attempt. The agent of the first attempt then returns
// another result, which is refused, and so is a second decision about the same attempt. Neither
// starts a step again.
func TestWorkflowRefusesLateResults(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "accepted", Name: "Accepted", AgentLimit: 3, Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)},
		Steps: []*webv1.WorkflowStep{{Id: "do", Name: "Do", Agent: "main", Instructions: "Do the work.", MaxAttempts: 3},
			{Id: "accept", Name: "Accept", Decision: true, After: []string{"do"}}}})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {sevenWait("first"), returnResult("one", "A result."), sevenWait("second"), returnResult("two", "A late result."), sevenWait("end")}})
	project := f.create(t, "accepted", "A page", true)
	lead := project.GetLeadAgentId()
	start, _ := f.startAgentOf(t, lead)
	f.release(t, start, "first")
	decision := func(attempt uint32) func(*webv1.WorkflowRun) bool {
		return func(run *webv1.WorkflowRun) bool {
			step := runStep(run, "accept")
			return step.GetState() == webv1.WorkflowStepState_WORKFLOW_STEP_STATE_DECISION && step.GetAttempt() == attempt && step.GetOwnerDecides()
		}
	}
	run := f.waitRun(t, project.GetProjectId(), "the owner's decision", decision(1))
	decide := func(attempt uint32, approved bool) error {
		_, err := f.flows.DecideStep(t.Context(), partThreeBKeyed(&webv1.DecideStepRequest{RunId: run.GetId(), StepId: "accept", Attempt: attempt, Approved: approved, Reason: "The title is wrong."}))
		return err
	}
	if err := decide(1, false); err != nil {
		t.Fatalf("The refusal was not taken: %v", err)
	}
	if err := decide(1, true); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("A second decision of one attempt was answered with %v.", err)
	}
	run = f.waitRun(t, project.GetProjectId(), "the second attempt to work", func(run *webv1.WorkflowRun) bool {
		return runStep(run, "do").GetAttempt() == 2 && runStep(run, "do").GetState() == webv1.WorkflowStepState_WORKFLOW_STEP_STATE_WORKING
	})
	again := runStep(run, "do").GetAgentId()
	if again == lead {
		t.Fatal("The second attempt has the agent of the first one.")
	}
	againStart, command := f.startAgentOf(t, again)
	if !strings.Contains(command.GetGoal(), "The title is wrong.") {
		t.Fatalf("The second attempt did not hear the reason: %q", command.GetGoal())
	}
	f.release(t, start, "second")
	if kind := f.refused(t, start, lead, "two", func(r *linkv1.CallToolRequest) bool { return r.GetReturnResult().GetResult() == "A late result." }); kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_STEP_NOT_CURRENT {
		t.Fatalf("The late result was refused as %s.", kind)
	}
	if now := f.runOf(t, project.GetProjectId()); runStep(now, "do").GetAttempt() != 2 || runStep(now, "do").GetState() != webv1.WorkflowStepState_WORKFLOW_STEP_STATE_WORKING {
		t.Fatalf("The late result changed the run to %v.", now)
	}
	f.release(t, againStart, "first")
	f.waitRun(t, project.GetProjectId(), "the second decision", decision(2))
	if err := decide(2, true); err != nil {
		t.Fatal(err)
	}
	f.waitRun(t, project.GetProjectId(), "the run to finish", func(run *webv1.WorkflowRun) bool {
		return run.GetState() == webv1.WorkflowRunState_WORKFLOW_RUN_STATE_FINISHED
	})
	if n := scalar[int](t, f.db, "SELECT count(*) FROM agents"); n != 2 {
		t.Fatalf("The project has %d agents, want one for each attempt.", n)
	}
}

// A workflow without numbers has Studio's limits: four agents of one place, and twelve of the run
// over every place. A place with a number of its own can hold more.
func TestWorkflowInheritsAndRaisesLimits(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Start your helpers."))
	places := []string{"few", "many", "more"}
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "crowd", Name: "Crowd", Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{
		ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = places }),
		ownPlace("few", "starter", nil), ownPlace("many", "starter", func(a *webv1.WorkflowAgent) { a.Limit = 6 }), ownPlace("more", "starter", nil)}})
	if _, err := f.page.SetRunnerAgentLimit(t.Context(), partThreeBKeyed(&webv1.SetRunnerAgentLimitRequest{Id: f.id, Limit: 32})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, sprintSixWait, "the machine's new limit", func() bool {
		return waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE).GetAgentLimit() == 32
	})
	var turn []sprintSevenAction
	want := map[string]string{}
	ask := func(place string, number int, reason string) {
		name := place + "-" + strconv.Itoa(number)
		turn = append(turn, sevenCall(sprintSevenCall{Tool: "start_worker", Result: name, Arguments: sprintSevenStartArguments("builder", "Task "+name, map[string]any{"agent": place})}))
		want[name] = reason
	}
	for n := range 4 {
		ask("few", n, "")
	}
	ask("few", 4, "The run has 4 agents of few, which is the limit.")
	for n := range 6 {
		ask("many", n, "")
	}
	ask("more", 0, "")
	ask("more", 1, "The run has 12 agents, which is its limit.")
	f.stepTurns(map[string][]sprintSevenAction{"Do": append(turn, sevenWait("end"))})
	project := f.create(t, "crowd", "A crowd", true)
	start, _ := f.startAgentOf(t, project.GetLeadAgentId())
	for name, reason := range want {
		reply := f.succeeded(t, start, name)
		if got := partThreeAText(reply, "waits_because"); got != reason || (partThreeAText(reply, "worker_id") == "") != (reason != "") {
			t.Errorf("The start %s waits because of %q, want %q.", name, got, reason)
		}
	}
	if run := f.runOf(t, project.GetProjectId()); run.GetAgentLimit() != 12 || run.GetAgentsNow() != 12 || len(run.GetQueue()) != 2 {
		t.Errorf("The run view shows %d agents of %d and %d waiting starts.", run.GetAgentsNow(), run.GetAgentLimit(), len(run.GetQueue()))
	}
}

// The owner's version of a shipped profile reaches the next run. Retiring it gives later runs the
// shipped profile again, and the run that began with it keeps it.
func TestWorkflowRetiredVersionGivesTheShippedOneBack(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	ref := globalRef(webv1.DefinitionKind_DEFINITION_KIND_AGENT, "writer")
	shipped, err := f.flows.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{
		Ref: &webv1.DefinitionRef{Kind: ref.GetKind(), Scope: webv1.DefinitionScope_DEFINITION_SCOPE_SHIPPED, Id: "writer"}}))
	if err != nil {
		t.Fatal(err)
	}
	own := proto.CloneOf(shipped.Msg.GetProfile())
	own.Prompt = "The owner's own text for the writer."
	f.saveProfile(t, 0, own)
	first := f.create(t, "one-writer", "The first note", false)
	f.startAgentOf(t, first.GetLeadAgentId())
	f.decide(t, ref, 1, webv1.DefinitionDecision_DEFINITION_DECISION_RETIRE)
	second := f.create(t, "one-writer", "The second note", false)
	f.startAgentOf(t, second.GetLeadAgentId())
	if text := f.instructionsOf(t, first.GetLeadAgentId()); !strings.Contains(text, own.GetPrompt()) {
		t.Error("The run that began with the owner's version lost it.")
	}
	if text := f.instructionsOf(t, second.GetLeadAgentId()); strings.Contains(text, own.GetPrompt()) || !strings.Contains(text, strings.TrimSpace(shipped.Msg.GetProfile().GetPrompt())) {
		t.Error("The run after the retirement does not have the shipped text.")
	}
	if latest := f.log.latest(first.GetLeadAgentId()); latest.GetState() == webv1.AgentState_AGENT_STATE_STOPPED {
		t.Error("The retirement stopped the agent of the open run.")
	}
}
