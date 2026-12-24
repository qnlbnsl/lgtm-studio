package linktest

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const (
	stepWorking  = webv1.WorkflowStepState_WORKFLOW_STEP_STATE_WORKING
	stepDecision = webv1.WorkflowStepState_WORKFLOW_STEP_STATE_DECISION
	stepBlocked  = webv1.WorkflowStepState_WORKFLOW_STEP_STATE_BLOCKED
	stepWaiting  = webv1.WorkflowStepState_WORKFLOW_STEP_STATE_WAITING
	runFinished  = webv1.WorkflowRunState_WORKFLOW_RUN_STATE_FINISHED
	runStopped   = webv1.WorkflowRunState_WORKFLOW_RUN_STATE_STOPPED
)

func stepIs(id string, state webv1.WorkflowStepState, attempt uint32) func(*webv1.WorkflowRun) bool {
	return func(run *webv1.WorkflowRun) bool {
		step := runStep(run, id)
		return step.GetState() == state && step.GetAttempt() == attempt
	}
}

func (f *workflowsFixture) decideStep(t *testing.T, run *webv1.WorkflowRun, step string, attempt uint32, approved bool) error {
	t.Helper()
	_, err := f.flows.DecideStep(t.Context(), partThreeBKeyed(&webv1.DecideStepRequest{RunId: run.GetId(), StepId: step, Attempt: attempt, Approved: approved, Reason: "Revise."}))
	return err
}

func (f *workflowsFixture) retryStep(t *testing.T, run *webv1.WorkflowRun, step string, attempt uint32) error {
	t.Helper()
	_, err := f.flows.RetryStep(t.Context(), partThreeBKeyed(&webv1.RetryStepRequest{RunId: run.GetId(), StepId: step, Attempt: attempt}))
	return err
}

func ownerStep(id, name string, after ...string) *webv1.WorkflowStep {
	return &webv1.WorkflowStep{Id: id, Name: name, Decision: true, After: after}
}

// Only the agent of the attempt that works now starts agents. An agent that returned its result
// starts nobody, and neither does the agent of an attempt that was refused and done again. Such an
// agent still gets the stored reply to a call that was answered before.
func TestWorkflowOnlyTheCurrentAttemptStartsAgents(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Start a helper."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "accepted", Name: "Accepted", AgentLimit: 5, Steps: append(oneStep("main"), ownerStep("accept", "Accept", "do")),
		Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} }), ownPlace("helper", "starter", nil)}})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {returnResult("one", "A result."), sevenWait("returned"), helperStart("after", "Work after the result"),
		sevenWait("replaced"), helperStart("late", "Work of an old attempt"), sevenWait("end")}})
	project := f.create(t, "accepted", "A page", true)
	start, _ := f.startAgentOf(t, project.GetLeadAgentId())
	run := f.waitRun(t, project.GetProjectId(), "the decision", stepIs("accept", stepDecision, 1))
	refused := func(call string) {
		t.Helper()
		if reply := f.record(t, start, call); reply.succeeded() || !strings.Contains(reply.text(), "attempt") {
			t.Fatalf("The call %s of an agent without a current attempt was answered with %s.", call, reply.text())
		}
	}
	f.release(t, start, "returned")
	refused("after")
	if err := f.decideStep(t, run, "accept", 1, false); err != nil {
		t.Fatal(err)
	}
	f.waitRun(t, project.GetProjectId(), "the second attempt", stepIs("do", stepWorking, 2))
	f.release(t, start, "replaced")
	refused("late")
	if n := scalar[int](t, f.db, "SELECT count(*) FROM agents"); n != 2 {
		t.Fatalf("The project has %d agents, want one for each attempt.", n)
	}
	if n := scalar[int](t, f.db, "SELECT count(*) FROM workflow_queued_starts WHERE work NOT LIKE 'step:%'"); n != 0 {
		t.Fatalf("%d starts of an old attempt wait.", n)
	}
}

// Two decisions judge one draft. The refusal of one ends the other one too, so that its later
// approval counts for nothing, and the new draft needs both decisions again.
func TestWorkflowRefusalEndsTheOtherDecisionsOfTheDraft(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Do the work."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "two", Name: "Two decisions", Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)},
		Steps: append(oneStep("main"), ownerStep("a", "First", "do"), ownerStep("b", "Second", "do"))})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {sevenWait("go"), returnResult("r", "Draft."), sevenWait("end")}})
	project := f.create(t, "two", "Make a draft.", true)
	id := project.GetProjectId()
	start, _ := f.startAgentOf(t, project.GetLeadAgentId())
	f.release(t, start, "go")
	run := f.waitRun(t, id, "both decisions", stepIs("b", stepDecision, 1))
	if err := f.decideStep(t, run, "a", 1, false); err != nil {
		t.Fatal(err)
	}
	if err := f.decideStep(t, run, "b", 1, true); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("The approval of the refused draft was answered with %v.", err)
	}
	if step := runStep(f.runOf(t, id), "b"); step.GetState() != stepWaiting || step.GetCanStartAgain() {
		t.Fatalf("The second decision is %v while the new draft is made.", step)
	}
	run = f.waitRun(t, id, "the second draft", stepIs("do", stepWorking, 2))
	again, command := f.startAgentOf(t, runStep(run, "do").GetAgentId())
	if strings.Count(command.GetGoal(), "refused the last result") != 1 {
		t.Fatalf("The second attempt hears %q, want the one refusal.", command.GetGoal())
	}
	f.release(t, again, "go")
	f.waitRun(t, id, "both decisions about the second draft", func(run *webv1.WorkflowRun) bool {
		return stepIs("a", stepDecision, 2)(run) && stepIs("b", stepDecision, 2)(run)
	})
	if err := f.decideStep(t, run, "a", 2, true); err != nil {
		t.Fatal(err)
	}
	if state := f.runOf(t, id).GetState(); state == runFinished {
		t.Fatal("One approval finished the run that needs two.")
	}
	if err := f.decideStep(t, run, "b", 2, true); err != nil {
		t.Fatal(err)
	}
	f.waitRun(t, id, "the end of the run", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
}

// A refusal stops the run when its step has no attempt left. The other decision of that run then
// changes nothing and queues no step.
func TestWorkflowStoppedRunTakesNoDecision(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Do the work."))
	steps := append(oneStep("main"), ownerStep("reject", "Reject", "do"), ownerStep("accept", "Accept", "do"),
		&webv1.WorkflowStep{Id: "next", Name: "Next", Agent: "main", Instructions: "Go on.", After: []string{"accept"}})
	steps[0].MaxAttempts = 1
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "once", Name: "Once", Steps: steps, Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)}})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {returnResult("r", "The result."), sevenWait("end")}})
	project := f.create(t, "once", "Work", true)
	run := f.waitRun(t, project.GetProjectId(), "the decisions", stepIs("accept", stepDecision, 1))
	if err := f.decideStep(t, run, "reject", 1, false); err != nil {
		t.Fatal(err)
	}
	if err := f.decideStep(t, run, "accept", 1, true); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The decision of a stopped run was answered with %v.", err)
	}
	if now := f.runOf(t, project.GetProjectId()); now.GetState() != runStopped || runStep(now, "next").GetAttempt() != 0 || len(now.GetQueue()) != 0 {
		t.Fatalf("The late decision changed the stopped run to %v.", now)
	}
	if n := scalar[int](t, f.db, "SELECT count(*) FROM workflow_queued_starts"); n != 0 {
		t.Fatalf("%d starts of the stopped run were queued.", n)
	}
}

// The owner's approval after the revocation of the run's workflow does not finish the run.
func TestWorkflowRevokedVersionTakesNoDecision(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "accepted", Name: "Accepted", Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)},
		Steps: append(oneStep("main"), ownerStep("accept", "Accept", "do"))})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {returnResult("one", "A result."), sevenWait("end")}})
	project := f.create(t, "accepted", "A page", true)
	run := f.waitRun(t, project.GetProjectId(), "the decision", stepIs("accept", stepDecision, 1))
	f.decide(t, globalRef(webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW, "accepted"), 1, webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE)
	if err := f.decideStep(t, run, "accept", 1, true); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The approval under a revoked version was answered with %v.", err)
	}
	now := f.runOf(t, project.GetProjectId())
	if step := runStep(now, "accept"); now.GetState() == runFinished || step.GetState() != stepBlocked || step.GetCanStartAgain() || !strings.Contains(step.GetResult(), "revoked") {
		t.Fatalf("The run under the revoked version is %v.", now)
	}
}

// The run view offers to start a step again exactly when the server accepts it: after the step's
// agent stopped or failed, and not while it works.
func TestWorkflowShowsTheStepWhoseAgentEnded(t *testing.T) {
	t.Parallel()
	for _, end := range []string{"stopped", "failed"} {
		t.Run(end, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			code := 9
			f.stepTurns(map[string][]sprintSevenAction{"Write": {sevenWait("go"), {sprintSixAction: sprintSixAction{Exit: &code}}}})
			project := f.create(t, "one-writer", "Write a story", false)
			start, _ := f.startAgentOf(t, project.GetLeadAgentId())
			working := f.waitRun(t, project.GetProjectId(), "the writer", stepIs("write", stepWorking, 1))
			if runStep(working, "write").GetCanStartAgain() {
				t.Fatal("The working step offers to start again.")
			}
			if err := f.retryStep(t, working, "write", 1); connect.CodeOf(err) != connect.CodeAborted {
				t.Fatalf("The retry of a working step was answered with %v.", err)
			}
			if end == "stopped" {
				f.stopAgent(t, project.GetLeadAgentId())
			} else {
				f.release(t, start, "go")
			}
			run := f.waitRun(t, project.GetProjectId(), "the ended writer", stepIs("write", stepBlocked, 1))
			if step := runStep(run, "write"); !step.GetCanStartAgain() || !strings.Contains(step.GetResult(), end) {
				t.Fatalf("The step of the %s agent is %v.", end, step)
			}
			if err := f.retryStep(t, run, "write", 1); err != nil {
				t.Fatalf("The step that offers to start again was refused: %v", err)
			}
			f.waitRun(t, project.GetProjectId(), "the second writer", stepIs("write", stepWorking, 2))
		})
	}
}
