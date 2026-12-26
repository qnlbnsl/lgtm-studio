package linktest

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// stepAt returns a step of a run or of a run below it: the names lead from the top run down.
func stepAt(run *webv1.WorkflowRun, names ...string) *webv1.WorkflowRunStep {
	step := runStep(run, names[0])
	for _, name := range names[1:] {
		step = runStep(step.GetRun(), name)
	}
	return step
}

func stepIsAt(state webv1.WorkflowStepState, names ...string) func(*webv1.WorkflowRun) bool {
	return func(run *webv1.WorkflowRun) bool { return stepAt(run, names...).GetState() == state }
}

func startsWorkflow(id, name, workflowID string, after ...string) *webv1.WorkflowStep {
	return &webv1.WorkflowStep{Id: id, Name: name, Workflow: workflowID, Instructions: "Hand it over.", After: after}
}

func agentStep(id, name, agent string, after ...string) *webv1.WorkflowStep {
	return &webv1.WorkflowStep{Id: id, Name: name, Agent: agent, Instructions: "Do " + name + ".", After: after}
}

// saveNested saves the workflow "outer", whose step "make" starts the workflow "inner".
func (f *workflowsFixture) saveNested(t *testing.T, outer, inner []*webv1.WorkflowStep, more ...*webv1.WorkflowAgent) {
	t.Helper()
	f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
	reads := func(a *webv1.WorkflowAgent) { a.ResultsFrom = []string{"main"} }
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "inner", Name: "Inner", Steps: inner, Agents: append([]*webv1.WorkflowAgent{ownPlace("main", "starter", reads)}, more...)})
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "outer", Name: "Outer", Steps: outer, Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", reads)}})
}

// The machine runs one agent, and the tree has three levels of steps that need one. The step that starts
// the workflow holds no place, so the tree finishes, also when the server restarts in the middle. Each step
// finds the committed work of the one before it across the workflows. A place in the folder of the lead
// shares the checkout of the first agent of its own workflow, with the draft that it did not commit.
func TestNestedWorkflowOnAMachineWithOnePlace(t *testing.T) {
	t.Parallel()
	for name, childFirst := range map[string]bool{"a later step starts it": false, "the first step starts it": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			f.limitAgents(t, 1)
			outer := []*webv1.WorkflowStep{agentStep("draft", "Draft", "main"), startsWorkflow("make", "Make", "inner", "draft"), agentStep("end", "End", "main", "make")}
			order := [][]string{{"draft"}, {"make", "build"}, {"make", "polish"}, {"end"}}
			if childFirst {
				outer = []*webv1.WorkflowStep{startsWorkflow("make", "Make", "inner"), agentStep("end", "End", "main", "make")}
				order = order[1:]
			}
			f.saveNested(t, outer, []*webv1.WorkflowStep{agentStep("build", "Build", "main"), agentStep("polish", "Polish", "beside", "build")},
				ownPlace("beside", "starter", func(a *webv1.WorkflowAgent) {
					a.Folder, a.ResultsFrom = webv1.AgentFolder_AGENT_FOLDER_LEAD, []string{"main"}
				}))
			turn := func(result string) []sprintSevenAction {
				return []sprintSevenAction{{Where: "where"}, sevenWait("go"), returnResult("result", result), sevenText("Finished")}
			}
			f.stepTurns(map[string][]sprintSevenAction{"Draft": turn("The draft."), "Build": turn("The build."), "Polish": turn("The polish."), "End": turn("The end.")})
			project := f.create(t, "outer", "Write a note", true)
			var before, folder string
			for i, step := range order {
				run := f.waitRun(t, project.GetProjectId(), "the step "+strings.Join(step, " "), stepIsAt(stepWorking, step...))
				start, command := f.startAgentOf(t, stepAt(run, step...).GetAgentId())
				last := step[len(step)-1]
				if i == 0 && stepAt(run, step...).GetAgentId() != project.GetLeadAgentId() {
					t.Fatal("The project's lead does not do the first step.")
				}
				if want := map[string]string{"polish": "The build.", "end": "The polish."}[last]; !strings.Contains(command.GetGoal(), want) {
					t.Errorf("The step %s does not hear %q: %s", last, want, command.GetGoal())
				}
				previous := folder
				folder = f.where(t, start, "where").Folder
				if before != "" {
					if text := fileText(filepath.Join(folder, before+".txt")); text != before {
						t.Fatalf("The step %s finds the committed work of the step %s %s.", last, before, text)
					}
				}
				if shares := folder == previous; shares != (last == "polish") {
					t.Fatalf("The step %s shares the folder of the step before it: %t.", last, shares)
				}
				if last == "polish" && fileText(filepath.Join(folder, "unsaved.txt")) != "build" {
					t.Error("The agent beside the first one does not see its draft.")
				}
				if err := os.WriteFile(filepath.Join(folder, last+".txt"), []byte(last), 0o600); err != nil {
					t.Fatal(err)
				}
				workflowGit(t, folder, "add", last+".txt")
				workflowGit(t, folder, "commit", "--quiet", "-m", "Do the step "+last)
				if last == "build" {
					if err := os.WriteFile(filepath.Join(folder, "unsaved.txt"), []byte("build"), 0o600); err != nil {
						t.Fatal(err)
					}
					f.server.Restart(t)
					f.leg = f.nextWelcomed(t, "the stream after the restart of the server")
				}
				f.release(t, start, "go")
				before = last
			}
			run := f.waitRun(t, project.GetProjectId(), "the end of the tree", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
			if result := stepAt(run, "make").GetResult(); result != "The polish." {
				t.Errorf("The step above has the result %q.", result)
			}
			if n := scalar[int](t, f.db, "SELECT count(*) FROM workflow_runs"); n != 2 {
				t.Errorf("The tree has %d runs, want one for each workflow.", n)
			}
			if n := scalar[int](t, f.db, "SELECT count(*) FROM agents"); n != len(order) {
				t.Errorf("The tree had %d agents, want one for each step.", n)
			}
		})
	}
}

// The owner revokes the workflow above, or a profile that only the run above keeps, while the machine of the
// agent below is away. The page counts that agent before. A revoked profile of no run above changes nothing. The waiting start below is cancelled at once. The machine hears the stop when it connects,
// the agent's calls are refused, its process ends, and its uncommitted file stays.
func TestNestedRevocationWithTheMachineAway(t *testing.T) {
	t.Parallel()
	running := func(versions []*webv1.DefinitionVersion, version uint32) uint32 {
		i := slices.IndexFunc(versions, func(v *webv1.DefinitionVersion) bool { return v.GetVersion() == version })
		return versions[i].GetRunningAgents()
	}
	for name, c := range map[string]struct {
		ref           *webv1.DefinitionRef
		version       uint32
		says, refused string
	}{
		"the workflow above": {globalRef(webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW, "outer"), 2, "revoked version 2 of the workflow Outer", "revoked version 2 of the workflow Outer"},
		"a profile above":    {globalRef(webv1.DefinitionKind_DEFINITION_KIND_AGENT, "granter"), 1, "revoked version 1 of the profile Profile granter", "The run of this agent's assignment has ended."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ref, version, says, refused := c.ref, c.version, c.says, c.refused
			f := newWorkflowsFixture(t)
			f.limitAgents(t, 1)
			f.saveNested(t, []*webv1.WorkflowStep{agentStep("draft", "Draft", "main"), startsWorkflow("make", "Make", "inner", "draft")},
				[]*webv1.WorkflowStep{agentStep("build", "Build", "main"), agentStep("left", "Left", "main", "build"), agentStep("right", "Right", "main", "build")})
			granter := ownPlace("grants", "granter", nil)
			f.saveProfile(t, 0, starterProfile("granter", "Do your step."))
			f.saveProfile(t, 0, starterProfile("stranger", "Do your step."))
			f.saveWorkflow(t, 1, &webv1.Workflow{Id: "outer", Name: "Outer", Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil), granter},
				Steps: []*webv1.WorkflowStep{agentStep("draft", "Draft", "main"), startsWorkflow("make", "Make", "inner", "draft")}})
			hold := []sprintSevenAction{{Where: "where"}, sevenWait("go"), returnResult("result", "Too late."), sevenWait("end")}
			f.stepTurns(map[string][]sprintSevenAction{"Draft": {returnResult("result", "Done."), sevenText("Finished")}, "Build": {returnResult("result", "Done."), sevenText("Finished")}, "Left": hold, "Right": hold})
			project := f.create(t, "outer", "Write a note", true)
			at := func(run *webv1.WorkflowRun) (working, queued string) {
				for _, step := range []string{"left", "right"} {
					switch stepAt(run, "make", step).GetState() {
					case stepWorking:
						working = step
					case webv1.WorkflowStepState_WORKFLOW_STEP_STATE_QUEUED:
						queued = step
					}
				}
				return working, queued
			}
			run := f.waitRun(t, project.GetProjectId(), "one of the two steps to work while the other one waits", func(run *webv1.WorkflowRun) bool {
				working, queued := at(run)
				return working != "" && queued != ""
			})
			working, _ := at(run)
			agent := stepAt(run, "make", working).GetAgentId()
			start, _ := f.startAgentOf(t, agent)
			folder := f.where(t, start, "where").Folder
			if err := os.WriteFile(filepath.Join(folder, "unsaved.txt"), []byte("kept"), 0o600); err != nil {
				t.Fatal(err)
			}
			shown, err := f.flows.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref}))
			if err != nil {
				t.Fatal(err)
			}
			if n := running(shown.Msg.GetVersions(), version); n < 1 {
				t.Errorf("The page counts %d agents that a revocation stops.", n)
			}
			waitFor(t, sprintSixWait, "the run of the agent below", func() bool {
				return scalar[bool](t, f.db, "SELECT run_id IS NOT NULL FROM agents WHERE id = $1", agent)
			})
			late := &linkv1.CallToolRequest{StartId: start, RunId: scalar[string](t, f.db, "SELECT run_id FROM agents WHERE id = $1", agent),
				Tool: &linkv1.CallToolRequest_ReturnResult{ReturnResult: &linkv1.ReturnResultRequest{Result: "Too late."}}}

			f.cut(t)
			waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
			f.decide(t, globalRef(webv1.DefinitionKind_DEFINITION_KIND_AGENT, "stranger"), 1, webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE)
			if state := stepAt(f.runOf(t, project.GetProjectId()), "make").GetState(); state != stepWorking {
				t.Fatalf("The revocation of another profile left the step above %v.", state)
			}
			f.decide(t, ref, version, webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE)
			run = f.runOf(t, project.GetProjectId())
			if make := stepAt(run, "make"); make.GetState() != stepBlocked || !strings.Contains(make.GetWaitsFor(), says) || make.GetResolver() != "the owner" {
				t.Errorf("The step above says %q to %q.", make.GetWaitsFor(), make.GetResolver())
			}
			if n := scalar[int](t, f.db, "SELECT count(*) FROM workflow_queued_starts WHERE state = 'waiting'"); n != 0 {
				t.Errorf("%d starts still wait.", n)
			}
			waitFor(t, sprintSixWait, "the stored stop of the agent below", func() bool { return f.stopIntents(t, agent) == 1 })
			f.reopen(t)
			if refusal := f.forge(t, agent, late); !strings.Contains(refusal.GetSentence(), refused) {
				t.Errorf("A call of the agent below was answered with %v.", refusal)
			}
			f.log.wait(t, sprintSixWait, "the agent below to stop", agent, func(a *webv1.Agent) bool { return a.GetState() == webv1.AgentState_AGENT_STATE_STOPPED })
			if text := fileText(filepath.Join(folder, "unsaved.txt")); text != "kept" {
				t.Fatalf("The checkout of the stopped agent lost its work: %s", text)
			}
			if n := scalar[int](t, f.db, "SELECT count(*) FROM agents"); n != 3 {
				t.Errorf("The project has %d agents. A step began after the revocation.", n)
			}
		})
	}
}

// The owner chooses another workflow for the project, refuses the step before, or archives and deletes the
// project. The run below ends each time, its agent stops, and a file that it did not commit stays.
func TestNestedRunEndsWithTheStepAbove(t *testing.T) {
	t.Parallel()
	for _, cause := range []string{"another workflow", "another attempt", "delete"} {
		t.Run(cause, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			f.saveNested(t, []*webv1.WorkflowStep{agentStep("draft", "Draft", "main"), startsWorkflow("make", "Make", "inner", "draft"), ownerStep("accept", "Accept", "draft")},
				[]*webv1.WorkflowStep{agentStep("build", "Build", "main"), agentStep("polish", "Polish", "main", "build")})
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "one", Name: "One", Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)}})
			f.stepTurns(map[string][]sprintSevenAction{"Draft": {returnResult("result", "Done."), sevenText("Finished")}, "Build": {{Where: "where"}, sevenWait("end")}})
			project := f.create(t, "outer", "Write a note", true)
			run := f.waitRun(t, project.GetProjectId(), "the step below", stepIsAt(stepWorking, "make", "build"))
			agent := stepAt(run, "make", "build").GetAgentId()
			start, _ := f.startAgentOf(t, agent)
			folder := f.where(t, start, "where").Folder
			if err := os.WriteFile(filepath.Join(folder, "unsaved.txt"), []byte("kept"), 0o600); err != nil {
				t.Fatal(err)
			}
			if cause != "another attempt" {
				// Studio asks for a project without working agents. The run below still stands open.
				for _, id := range []string{agent, project.GetLeadAgentId()} {
					if _, err := f.agents.StopAgent(t.Context(), s1RepoKeyed(&webv1.StopAgentRequest{AgentId: id})); err != nil {
						t.Fatal(err)
					}
					f.waitStopped(t, id)
				}
				f.waitRun(t, project.GetProjectId(), "the step below to stand still", stepIsAt(stepBlocked, "make", "build"))
			}
			switch cause {
			case "another workflow":
				if _, err := f.flows.ChooseWorkflow(t.Context(), partThreeBKeyed(&webv1.ChooseWorkflowRequest{Subject: &webv1.ChooseWorkflowRequest_ProjectId{ProjectId: project.GetProjectId()}, WorkflowId: "one"})); err != nil {
					t.Fatal(err)
				}
			case "another attempt":
				// The refusal of the draft makes the step that built on it void.
				if err := f.decideStep(t, run, "accept", 1, false); err != nil {
					t.Fatal(err)
				}
				f.waitRun(t, project.GetProjectId(), "the second attempt", func(run *webv1.WorkflowRun) bool {
					return stepAt(run, "make").GetAttempt() == 2 && stepAt(run, "make", "build").GetState() == stepWorking && stepAt(run, "make", "build").GetAgentId() != agent
				})
			case "delete":
				if _, err := f.projects.ArchiveProject(t.Context(), partThreeBKeyed(&webv1.ArchiveProjectRequest{ProjectId: project.GetProjectId()})); err != nil {
					t.Fatal(err)
				}
				if _, err := f.projects.DeleteProject(t.Context(), partThreeBKeyed(&webv1.DeleteProjectRequest{ProjectId: project.GetProjectId()})); err != nil {
					t.Fatal(err)
				}
			}
			f.waitStopped(t, agent)
			if text := fileText(filepath.Join(folder, "unsaved.txt")); text != "kept" {
				t.Fatalf("The checkout of the stopped agent lost its work: %s", text)
			}
			if cause == "delete" {
				// The runs ended with the project. The server gives back only a checkout without open work.
				if n := scalar[int](t, f.db, "SELECT count(*) FROM workflow_runs WHERE state = 'open'"); n != 0 {
					t.Errorf("%d runs of the deleted project are open.", n)
				}
				f.waitFoldersBack(t)
				time.Sleep(twoPasses)
				if n := scalar[int](t, f.db, "SELECT count(*) FROM workflow_reservations WHERE released_at IS NULL"); n != 0 {
					t.Errorf("The deleted project holds %d places.", n)
				}
				if text := fileText(filepath.Join(folder, "unsaved.txt")); text != "kept" {
					t.Errorf("The deleted project lost uncommitted work: %s", text)
				}
				return
			}
			if state := scalar[string](t, f.db, "SELECT r.state FROM workflow_assignments a JOIN workflow_runs r ON r.id = a.run_id WHERE a.agent_id = $1", agent); state != "stopped" {
				t.Errorf("The run below is %s.", state)
			}
		})
	}
}

// A helper on another machine still works when the step of its lead is over. It counts until it stopped
// there, so the helper of the workflow below waits for it.
func TestNestedRemoteHelperKeepsItsPlace(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	second := f.secondMachine(t).id
	f.saveProfile(t, 0, starterProfile("starter", "Start your helpers."))
	places := []*webv1.WorkflowAgent{ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts, a.ResultsFrom = []string{"helper"}, []string{"main"} }), ownPlace("helper", "starter", nil)}
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "inner", Name: "Inner", Steps: []*webv1.WorkflowStep{agentStep("build", "Build", "main")}, Agents: places})
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "outer", Name: "Outer", AgentLimit: 5, RunnerRequestLimit: 1, Agents: places,
		Steps: []*webv1.WorkflowStep{agentStep("draft", "Draft", "main"), startsWorkflow("make", "Make", "inner", "draft")}})
	f.stepTurns(map[string][]sprintSevenAction{"Draft": {sevenWait("go"), helperStart("one", "Task one"), sevenWait("return"), returnResult("result", "Done."), sevenText("Finished")},
		"Build": {sevenWait("go"), helperStart("two", "Task two"), sevenWait("end")}})
	steps := f.plan7
	f.plan7 = func(n int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := steps(n, id, start)
		if strings.Contains(start.GetGoal(), "Task ") {
			config.Turns = [][]sprintSevenAction{{sevenWait("end")}}
		}
		return config
	}
	project := f.create(t, "outer", "Work on two machines", true)
	id := project.GetProjectId()
	f.newAgentsOn(t, id, second)
	lead, _ := f.startAgentOf(t, project.GetLeadAgentId())
	f.release(t, lead, "go")
	first := partThreeAText(f.succeeded(t, lead, "one"), "worker_id")
	f.waitAgent(t, first, webv1.AgentState_AGENT_STATE_WORKING)
	own := scalar[string](t, f.db, "SELECT machine_id FROM projects WHERE id = $1", id)
	f.newAgentsOn(t, id, own)
	f.release(t, lead, "return")
	run := f.waitRun(t, id, "the step below", stepIsAt(stepWorking, "make", "build"))
	f.newAgentsOn(t, id, second)
	build, _ := f.startAgentOf(t, stepAt(run, "make", "build").GetAgentId())
	time.Sleep(twoPasses)
	f.release(t, build, "go")
	const reason = "The run above this run has 1 agent or job on other machines, which is its limit."
	if waiting := f.succeeded(t, build, "two"); partThreeAText(waiting, "worker_id") != "" || partThreeAText(waiting, "waits_because") != reason {
		t.Fatalf("The second start on the other machine was answered with %v.", waiting)
	}
	helper, _ := f.startAgentOf(t, first)
	f.release(t, helper, "end")
	f.waitStopped(t, first)
	f.waitRun(t, id, "the start of the second helper", func(run *webv1.WorkflowRun) bool { return len(stepAt(run, "make").GetRun().GetQueue()) == 0 })
	if n := scalar[int](t, f.db, "SELECT count(*) FROM agents WHERE machine_id = $1 AND holds_folder", second); n != 1 {
		t.Errorf("%d agents work on the other machine.", n)
	}
}

// A helper waits for a place in the run below when the owner stops its lead and archives the project. After the
// restore both steps say that the start of the helper was cancelled, beside the agent that stopped. The owner
// begins the step again, and the new attempt has no such note.
func TestNestedArchiveCancelsAWaitingHelper(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Start your helpers."))
	places := []*webv1.WorkflowAgent{ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts, a.ResultsFrom = []string{"helper"}, []string{"main"} }), ownPlace("helper", "starter", nil)}
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "inner", Name: "Inner", AgentLimit: 1, Steps: []*webv1.WorkflowStep{agentStep("build", "Build", "main")}, Agents: places})
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "outer", Name: "Outer", Agents: places, Steps: []*webv1.WorkflowStep{agentStep("draft", "Draft", "main"), startsWorkflow("make", "Make", "inner", "draft")}})
	f.stepTurns(map[string][]sprintSevenAction{"Draft": {returnResult("result", "Done."), sevenText("Finished")}, "Build": {helperStart("one", "Task one"), sevenWait("end")}})
	project := f.create(t, "outer", "Write a note", true)
	id := project.GetProjectId()
	run := f.waitRun(t, id, "the helper to wait", func(run *webv1.WorkflowRun) bool {
		queue := stepAt(run, "make").GetRun().GetQueue()
		return len(queue) == 1 && queue[0].GetAgent() == "helper"
	})
	for _, agent := range []string{stepAt(run, "make", "build").GetAgentId(), project.GetLeadAgentId()} {
		f.stopAgent(t, agent)
		// The stop itself cancels the helper, so the queue has nothing left to try while the agent stops.
		if queue := stepAt(f.runOf(t, id), "make").GetRun().GetQueue(); len(queue) != 0 {
			t.Fatalf("The stop left %d waiting starts.", len(queue))
		}
		f.waitStopped(t, agent)
	}
	if _, err := f.projects.ArchiveProject(t.Context(), partThreeBKeyed(&webv1.ArchiveProjectRequest{ProjectId: id})); err != nil {
		t.Fatal(err)
	}
	if _, err := f.projects.RestoreProject(t.Context(), partThreeBKeyed(&webv1.RestoreProjectRequest{ProjectId: id})); err != nil {
		t.Fatal(err)
	}
	run = f.runOf(t, id)
	const stopped, cancelled = "The agent stopped before it returned a result.", "The start of the agent helper was cancelled. The owner stopped the agent that asked for it."
	for _, step := range []*webv1.WorkflowRunStep{stepAt(run, "make"), stepAt(run, "make", "build")} {
		if !strings.Contains(step.GetWaitsFor(), stopped) || !strings.Contains(step.GetWaitsFor(), cancelled) || step.GetResolver() != "the owner" {
			t.Errorf("The step %s says %q to %q.", step.GetName(), step.GetWaitsFor(), step.GetResolver())
		}
	}
	if err := f.retryStep(t, stepAt(run, "make").GetRun(), "build", 1); err != nil {
		t.Fatal(err)
	}
	run = f.waitRun(t, id, "the second attempt", func(run *webv1.WorkflowRun) bool {
		build := stepAt(run, "make", "build")
		return build.GetState() == stepWorking && build.GetAttempt() == 2
	})
	if text := stepAt(run, "make").GetWaitsFor() + stepAt(run, "make", "build").GetWaitsFor(); strings.Contains(text, "cancelled") {
		t.Errorf("The second attempt says %q.", text)
	}
}

// Only the machine of an agent has the branch of its work. A step that goes on from that work starts there,
// whatever machine the owner chose for new agents, also as the first step of a started workflow. While that
// machine is away the start waits and names it. A step that goes on from nothing starts on the chosen machine.
func TestStepStartsOnTheMachineOfItsBranch(t *testing.T) {
	t.Parallel()
	for name, nested := range map[string]bool{"nested": true, "ordinary": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			second := f.secondMachine(t)
			results := func(from ...string) func(*webv1.WorkflowAgent) {
				return func(a *webv1.WorkflowAgent) { a.ResultsFrom = from }
			}
			f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "inner", Name: "Inner", Steps: []*webv1.WorkflowStep{agentStep("build", "Build", "main")},
				Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", results("main"))}})
			next, path := func(id, name, place string, after ...string) *webv1.WorkflowStep {
				return agentStep(id, name, place, after...)
			}, func(id string) []string { return []string{id} }
			if nested {
				next = func(id, name, _ string, after ...string) *webv1.WorkflowStep {
					return startsWorkflow(id, name, "inner", after...)
				}
				path = func(id string) []string { return []string{id, "build"} }
			}
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "outer", Name: "Outer", Steps: []*webv1.WorkflowStep{agentStep("draft", "Draft", "main"), next("here", "Here", "main", "draft"),
				agentStep("side", "Side", "side", "draft"), ownerStep("accept", "Accept", "side", "here"), next("there", "There", "last", "accept")},
				Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", results("main")), ownPlace("side", "starter", nil), ownPlace("last", "starter", results("side"))}})
			work := []sprintSevenAction{{Where: "where"}, sevenWait("go"), returnResult("result", "Done."), sevenText("Finished")}
			f.stepTurns(map[string][]sprintSevenAction{"Draft": work, "Here": work, "Side": work, "There": work, "Build": work})
			project := f.create(t, "outer", "Work on two machines", true)
			id := project.GetProjectId()
			own := scalar[string](t, f.db, "SELECT machine_id FROM projects WHERE id = $1", id)
			f.newAgentsOn(t, id, second.id)
			// works waits for the agent of a step, checks its machine and what it can read, and commits a file.
			works := func(agent, machine, reads, writes string) (start string) {
				t.Helper()
				start, _ = f.startAgentOf(t, agent)
				folder := f.where(t, start, "where").Folder
				if at := scalar[string](t, f.db, "SELECT machine_id FROM agents WHERE id = $1", agent); at != machine {
					t.Fatalf("The agent that writes %s works on the machine %s.", writes, at)
				}
				if reads != "" {
					if _, err := os.Stat(filepath.Join(folder, reads)); err != nil {
						t.Errorf("The agent that writes %s lacks the work before it: %v", writes, err)
					}
				}
				if err := os.WriteFile(filepath.Join(folder, writes), []byte("work"), 0o600); err != nil {
					t.Fatal(err)
				}
				for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-q", "--no-verify", "-m", "Add " + writes}} {
					if out, err := exec.Command("git", append([]string{"-C", folder}, args...)...).CombinedOutput(); err != nil {
						t.Fatalf("The work was not committed: %v, %s", err, out)
					}
				}
				return start
			}
			f.release(t, works(project.GetLeadAgentId(), own, "", "draft.txt"), "go")
			run := f.waitRun(t, id, "the step after the draft", stepIsAt(stepWorking, path("here")...))
			f.release(t, works(stepAt(run, path("here")...).GetAgentId(), own, "draft.txt", "here.txt"), "go")
			run = f.waitRun(t, id, "the step that goes on from nothing", stepIsAt(stepWorking, "side"))
			side := stepAt(run, "side").GetAgentId()
			f.release(t, works(side, second.id, "", "side.txt"), "go")
			run = f.waitRun(t, id, "the owner's decision", stepIsAt(webv1.WorkflowStepState_WORKFLOW_STEP_STATE_DECISION, "accept"))
			f.waitStopped(t, side)
			f.newAgentsOn(t, id, own)
			second.run.stop(t)
			waitForClient(t, f.page, second.id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
			if err := f.decideStep(t, run, "accept", 1, true); err != nil {
				t.Fatal(err)
			}
			const away = "The machine Second machine has the work that this start continues, and it is not connected."
			f.waitRun(t, id, "the last step to name the machine", func(run *webv1.WorkflowRun) bool {
				last := stepAt(run, path("there")...)
				return last.GetState() == stepQueued && last.GetWaitsFor() == away && strings.Contains(stepAt(run, "there").GetWaitsFor(), away)
			})
			startRunner(t, second.opts)
			run = f.waitRun(t, id, "the last step", stepIsAt(stepWorking, path("there")...))
			f.release(t, works(stepAt(run, path("there")...).GetAgentId(), second.id, "side.txt", "last.txt"), "go")
			f.waitRun(t, id, "the end of the run", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
		})
	}
}

// The run allows one agent. The lead finished its step and is idle, and its place is the only one. The server
// ends it for the next step, as it does on a full machine.
func TestWorkflowLeadGivesTheLastPlaceOfTheRun(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "one", Name: "One", AgentLimit: 1, Steps: []*webv1.WorkflowStep{agentStep("draft", "Draft", "main"), agentStep("build", "Build", "main", "draft")},
		Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.ResultsFrom = []string{"main"} })}})
	f.stepTurns(map[string][]sprintSevenAction{"Draft": {returnResult("result", "Done."), sevenText("Finished")}, "Build": {sevenWait("end")}})
	project := f.create(t, "one", "Work alone", true)
	f.waitRun(t, project.GetProjectId(), "the second step", stepIsAt(stepWorking, "build"))
	f.waitStopped(t, project.GetLeadAgentId())
}

// An archive is a pause. It cancels the start that waits, and the step says so, in the run that has it and
// at the step above. No decision is taken while the project is archived. After the restore nothing goes on
// by itself: the owner begins the step again, and decides. A run without another one below it behaves in the
// same way. A deleted project has no open run, and nobody decides or starts anything in it.
func TestNestedArchiveAndRestore(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ nested, deleted bool }{"nested": {true, false}, "ordinary": {false, false}, "nested and deleted": {true, true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			path := []string{"build"}
			work := []*webv1.WorkflowStep{agentStep("build", "Build", "main"), ownerStep("sign", "Sign", "build")}
			if c.nested {
				path = []string{"make", "build"}
				f.saveNested(t, []*webv1.WorkflowStep{agentStep("draft", "Draft", "main"), startsWorkflow("make", "Make", "inner", "draft")}, work)
			} else {
				work[0].After = []string{"draft"}
				f.saveNested(t, append([]*webv1.WorkflowStep{agentStep("draft", "Draft", "main")}, work...), []*webv1.WorkflowStep{agentStep("other", "Other", "main")})
			}
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "one", Name: "One", Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)}})
			f.limitAgents(t, 1)
			f.stepTurns(map[string][]sprintSevenAction{"Do": {sevenWait("end")}, "Draft": {sevenWait("go"), returnResult("result", "Done."), sevenText("Finished")},
				"Build": {returnResult("result", "Built."), sevenText("Finished")}})
			owner := func(run *webv1.WorkflowRun) *webv1.WorkflowRun {
				if c.nested {
					return stepAt(run, "make").GetRun()
				}
				return run
			}
			project := f.create(t, "outer", "Write a note", true)
			id := project.GetProjectId()
			draft, _ := f.startAgentOf(t, project.GetLeadAgentId())
			// Another project waits for the one place of the machine, and gets it before the next step does.
			other := f.create(t, "one", "Hold the place", true)
			f.release(t, draft, "go")
			f.waitAgent(t, other.GetLeadAgentId(), webv1.AgentState_AGENT_STATE_WORKING)
			f.waitRun(t, id, "the next step to wait", stepIsAt(stepQueued, path...))
			f.waitStopped(t, project.GetLeadAgentId())
			archive := func() {
				t.Helper()
				if _, err := f.projects.ArchiveProject(t.Context(), partThreeBKeyed(&webv1.ArchiveProjectRequest{ProjectId: id})); err != nil {
					t.Fatal(err)
				}
			}
			restore := func() {
				t.Helper()
				if _, err := f.projects.RestoreProject(t.Context(), partThreeBKeyed(&webv1.RestoreProjectRequest{ProjectId: id})); err != nil {
					t.Fatal(err)
				}
			}
			archive()
			run := f.runOf(t, id)
			if err := f.retryStep(t, owner(run), "build", 1); err == nil {
				t.Error("A step of the archived project began again.")
			}
			restore()
			f.stopAgent(t, other.GetLeadAgentId())
			f.waitStopped(t, other.GetLeadAgentId())
			time.Sleep(twoPasses)
			run = f.runOf(t, id)
			if run.GetState() != webv1.WorkflowRunState_WORKFLOW_RUN_STATE_OPEN || stepAt(run, path...).GetState() != stepBlocked {
				t.Fatalf("After the restore the run is %v.", run)
			}
			for i := range path {
				if step := stepAt(run, path[:i+1]...); !strings.Contains(step.GetWaitsFor(), "The owner stopped the project.") || step.GetResolver() != "the owner" {
					t.Errorf("The step %s says %q to %q.", step.GetName(), step.GetWaitsFor(), step.GetResolver())
				}
			}
			if err := f.retryStep(t, owner(run), "build", 1); err != nil {
				t.Fatal(err)
			}
			sign := append(slices.Clone(path[:len(path)-1]), "sign")
			run = f.waitRun(t, id, "the owner's decision", stepIsAt(webv1.WorkflowStepState_WORKFLOW_STEP_STATE_DECISION, sign...))
			for _, agent := range strings.Fields(scalar[string](t, f.db, "SELECT coalesce(string_agg(id, ' '), '') FROM agents WHERE project_id = $1 AND state <> 'stopped'", id)) {
				f.stopAgent(t, agent)
				f.waitStopped(t, agent)
			}
			archive()
			if err := f.decideStep(t, owner(run), "sign", 1, true); err == nil {
				t.Error("The owner decided in the archived project.")
			}
			if c.deleted {
				if _, err := f.projects.DeleteProject(t.Context(), partThreeBKeyed(&webv1.DeleteProjectRequest{ProjectId: id})); err != nil {
					t.Fatal(err)
				}
				if n := scalar[int](t, f.db, "SELECT count(*) FROM workflow_runs WHERE state = 'open' AND project_id = $1", id); n != 0 {
					t.Errorf("%d runs of the deleted project are open.", n)
				}
				if f.decideStep(t, owner(run), "sign", 1, true) == nil || f.retryStep(t, owner(run), "build", 2) == nil {
					t.Error("The deleted project goes on.")
				}
				return
			}
			restore()
			if err := f.decideStep(t, owner(run), "sign", 1, true); err != nil {
				t.Fatal(err)
			}
			f.waitRun(t, id, "the end of the run", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
		})
	}
}

func (f *workflowsFixture) waitStopped(t *testing.T, agent string) {
	t.Helper()
	waitFor(t, sprintSixWait, "the agent to stop", func() bool {
		return scalar[string](t, f.db, "SELECT state FROM agents WHERE id = $1", agent) == "stopped"
	})
}

// Two started workflows need the last place of the run above them, on a machine with room for both. One
// waits and names the limit. It begins when the other one is done, and each step ran once.
func TestNestedWorkflowsShareTheLastPlace(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveNested(t, []*webv1.WorkflowStep{agentStep("draft", "Draft", "main"), startsWorkflow("left", "Left", "inner", "draft"), startsWorkflow("right", "Right", "inner", "draft")},
		[]*webv1.WorkflowStep{agentStep("build", "Build", "main")})
	f.saveWorkflow(t, 1, &webv1.Workflow{Id: "outer", Name: "Outer", AgentLimit: 1, Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)},
		Steps: []*webv1.WorkflowStep{agentStep("draft", "Draft", "main"), startsWorkflow("left", "Left", "inner", "draft"), startsWorkflow("right", "Right", "inner", "draft")}})
	f.stepTurns(map[string][]sprintSevenAction{"Draft": {returnResult("result", "Done."), sevenText("Finished")}, "Build": {sevenWait("go"), returnResult("result", "Built."), sevenText("Finished")}})
	project := f.create(t, "outer", "Write a note", true)
	state := func(run *webv1.WorkflowRun, side string) webv1.WorkflowStepState {
		return stepAt(run, side, "build").GetState()
	}
	sides := []string{"left", "right"}
	run := f.waitRun(t, project.GetProjectId(), "one workflow to wait for the other", func(run *webv1.WorkflowRun) bool {
		return slices.ContainsFunc(sides, func(s string) bool { return state(run, s) == stepWorking }) &&
			slices.ContainsFunc(sides, func(s string) bool {
				return strings.Contains(stepAt(run, s, "build").GetWaitsFor(), "The run above this run has 1 agent, which is its limit.")
			})
	})
	if state(run, sides[0]) != stepWorking {
		slices.Reverse(sides)
	}
	for _, side := range sides {
		run = f.waitRun(t, project.GetProjectId(), "the workflow "+side, stepIsAt(stepWorking, side, "build"))
		start, _ := f.startAgentOf(t, stepAt(run, side, "build").GetAgentId())
		f.release(t, start, "go")
	}
	f.waitRun(t, project.GetProjectId(), "the end of the tree", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
	if n := scalar[int](t, f.db, "SELECT count(*) FROM agents"); n != 3 {
		t.Errorf("The tree had %d agents, want 3.", n)
	}
}
