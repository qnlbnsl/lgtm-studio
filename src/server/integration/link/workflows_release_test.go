package linktest

import (
	"os"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

func (f *workflowsFixture) twoPasses(t *testing.T) {
	t.Helper()
	f.server.PassQueue(t)
	f.server.PassQueue(t)
}

func queueSays(text string) func(*webv1.WorkflowRun) bool {
	return func(run *webv1.WorkflowRun) bool {
		return len(run.GetQueue()) == 1 && strings.Contains(run.GetQueue()[0].GetReason(), text)
	}
}

func (f *workflowsFixture) staysIdle(t *testing.T, agentID, why string) {
	t.Helper()
	f.waitAgent(t, agentID, webv1.AgentState_AGENT_STATE_IDLE)
	f.twoPasses(t)
	// A queue pass can deliver a notice that starts another turn.
	waitFor(t, sprintSixWait, "the lead to finish handling notices", func() bool {
		return scalar[string](t, f.db, "SELECT state FROM agents WHERE id = $1", agentID) == "idle" || f.stops(t) != ""
	})
	if state := scalar[string](t, f.db, "SELECT state FROM agents WHERE id = $1", agentID); state != "idle" || f.stops(t) != "" {
		t.Fatalf("%s, and the agent is %s with the stops %q.", why, state, f.stops(t))
	}
}

// An agent asked the owner a question and finished its step. It stays until the owner answered and its
// answer turn ended, also when its place on the full machine is needed or when the run is over.
func TestWorkflowAgentStaysForTheOwnersAnswer(t *testing.T) {
	t.Parallel()
	for name, more := range map[string][]*webv1.WorkflowStep{
		"a step waits":    {{Id: "more", Name: "More", Agent: "main", After: []string{"do"}, Instructions: "Go on."}},
		"the run is over": nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			f.limitAgents(t, 1)
			profile := starterProfile("starter", "Do your step.")
			profile.Tools, profile.Permissions = append(profile.Tools, "ask_owner"), append(profile.Permissions, "owner.ask")
			f.saveProfile(t, 0, profile)
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "asks", Name: "Asks", Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)}, Steps: append(oneStep("main"), more...)})
			ask := sevenCall(sprintSevenCall{Tool: "ask_owner", Result: "asked", Arguments: map[string]any{"question": "Publish this draft?", "recommendation": "Wait."}})
			f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
				config := f.config(id)
				config.Turns = [][]sprintSevenAction{{sevenWait("end")}}
				if n == 0 {
					config.Turns = [][]sprintSevenAction{{ask, returnResult("result", "A draft."), sevenText("Waiting")}, {sevenWait("answered"), sevenText("Thank you")}}
				}
				return config
			}
			project := f.create(t, "asks", "A draft", true)
			lead := project.GetLeadAgentId()
			start, _ := f.startAgentOf(t, lead)
			request := partThreeAText(f.succeeded(t, start, "asked"), "request_id")
			if more != nil {
				f.waitRun(t, project.GetProjectId(), "the step that waits for the answer", queueSays("waits for the owner's answer"))
			} else {
				f.waitRun(t, project.GetProjectId(), "the end of the run", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
			}
			f.staysIdle(t, lead, "The owner did not answer")
			requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
			if _, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: request, Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}}); err != nil {
				t.Fatalf("The owner could not answer the agent: %v", err)
			}
			f.waitAgent(t, lead, webv1.AgentState_AGENT_STATE_WORKING)
			f.twoPasses(t)
			if f.stops(t) != "" {
				t.Fatal("The agent was stopped while it read the answer.")
			}
			f.release(t, start, "answered")
			f.waitAgent(t, lead, webv1.AgentState_AGENT_STATE_STOPPED)
			if more != nil {
				f.waitRun(t, project.GetProjectId(), "the next step", stepIs("more", stepWorking, 1))
			}
		})
	}
}

// The lead of a finished step gives its place up only for a start that begins there. A decision of the
// owner needs no place, a helper that the lead asked for lost its authority with the step, and a machine
// that has room again needs no release.
func TestWorkflowLeadStaysWhenNothingCanUseItsPlace(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		next *webv1.WorkflowStep
		turn []sprintSevenAction
	}{
		"a decision and a helper without authority": {next: ownerStep("more", "Accept", "do"), turn: []sprintSevenAction{helperStart("helper", "Help")}},
		"a raised limit": {next: &webv1.WorkflowStep{Id: "more", Name: "More", Agent: "main", After: []string{"do"}, Instructions: "Go on."}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			f.limitAgents(t, 1)
			f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "two", Name: "Two", Steps: append(oneStep("main"), c.next), Agents: []*webv1.WorkflowAgent{
				ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} }), ownPlace("helper", "starter", nil)}})
			f.stepTurns(map[string][]sprintSevenAction{"Do": append(c.turn, sevenWait("work"), returnResult("result", "Done."), sevenWait("go"), sevenText("Finished")), "More": {sevenWait("end")}})
			project := f.create(t, "two", "Two steps", true)
			lead := project.GetLeadAgentId()
			start, _ := f.startAgentOf(t, lead)
			if c.turn != nil {
				f.succeeded(t, start, "helper")
				f.waitRun(t, project.GetProjectId(), "the helper that waits", queueSays("as many agents"))
				f.release(t, start, "work")
				f.release(t, start, "go")
				f.waitRun(t, project.GetProjectId(), "the decision", stepIs("more", stepDecision, 1))
				f.staysIdle(t, lead, "Only the owner has to act")
				if run := f.runOf(t, project.GetProjectId()); len(run.GetQueue()) != 0 || len(f.helpers(t, project.GetProjectId())) != 0 {
					t.Fatalf("The helper without authority still waits or began: %v.", run.GetQueue())
				}
				return
			}
			f.release(t, start, "work")
			f.waitRun(t, project.GetProjectId(), "the step that waits", queueSays("as many agents"))
			f.limitAgents(t, 2)
			f.release(t, start, "go")
			f.waitRun(t, project.GetProjectId(), "the next step", stepIs("more", stepWorking, 1))
			f.staysIdle(t, lead, "The machine has room")
		})
	}
}

// The machine runs two agents. The agent of the second step waits for a helper, which nothing but the
// idle lead of the first step holds back. The lead gives its place up, or the run would stand still.
func TestWorkflowLeadMakesRoomForAHelper(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.limitAgents(t, 2)
	f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "helped", Name: "Helped", Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil),
		ownPlace("next", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} }), ownPlace("helper", "starter", nil)},
		Steps: append(oneStep("main"), &webv1.WorkflowStep{Id: "more", Name: "More", Agent: "next", After: []string{"do"}, Instructions: "Go on."})})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {returnResult("result", "Done."), sevenText("Finished")}, "More": {helperStart("helper", "Help"), sevenText("Waiting")}})
	project := f.create(t, "helped", "With a helper", true)
	f.waitAgent(t, project.GetLeadAgentId(), webv1.AgentState_AGENT_STATE_STOPPED)
	waitFor(t, sprintSixWait, "the helper", func() bool {
		return scalar[int](t, f.db, "SELECT count(*) FROM workflow_assignments WHERE place = 'helper'") == 1
	})
}

// The first step ended, and the agents that worked for it hold every place of the machine: a helper of the
// lead, and a helper of that helper. Each of them gives its place up when it is idle, and the last step
// begins. One that still works or that waits for the owner goes on. A run that ended keeps none of them.
func TestWorkflowHelpersEndWithTheirStep(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ asks, last bool }{
		"a helper still works": {last: true}, "a helper asks the owner": {asks: true, last: true}, "the run is over": {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			f.limitAgents(t, 3)
			profile := starterProfile("starter", "Do your work.")
			profile.Tools, profile.Permissions = append(profile.Tools, "ask_owner"), append(profile.Permissions, "owner.ask")
			f.saveProfile(t, 0, profile)
			steps := oneStep("main")
			if c.last {
				steps = append(steps, &webv1.WorkflowStep{Id: "last", Name: "Last", Agent: "main", After: []string{"do"}, Instructions: "Go on."})
			}
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "helped", Name: "Helped", Steps: steps, Agents: []*webv1.WorkflowAgent{
				ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"team"} }),
				ownPlace("team", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} }), ownPlace("helper", "starter", nil)}})
			f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
				config := f.config(id)
				config.Turns = [][]sprintSevenAction{{returnResult("result", "Done."), sevenText("Finished")}}
				switch n {
				case 0:
					config.Turns = [][]sprintSevenAction{{sevenCall(sprintSevenCall{Tool: "start_worker", Result: "team", Arguments: sprintSevenStartArguments("team_lead", "Lead", map[string]any{"agent": "team"})}),
						sevenWait("report"), returnResult("result", "Done."), sevenText("Finished")}}
				case 1:
					config.Turns = [][]sprintSevenAction{{helperStart("helper", "Help"), sevenText("Waiting")}}
				case 2:
					config.Turns = [][]sprintSevenAction{{sevenWait("work"), sevenText("Helped")}}
					if c.asks {
						config.Turns = [][]sprintSevenAction{{sevenCall(sprintSevenCall{Tool: "ask_owner", Result: "asked", Arguments: map[string]any{"question": "Publish this draft?", "recommendation": "Wait."}}), sevenText("Asked")},
							{sevenText("Thank you")}}
					}
				}
				return config
			}
			project := f.create(t, "helped", "With helpers", true)
			lead := project.GetLeadAgentId()
			start, _ := f.startAgentOf(t, lead)
			team := partThreeAText(f.succeeded(t, start, "team"), "worker_id")
			teamStart, _ := f.startAgentOf(t, team)
			helper := partThreeAText(f.succeeded(t, teamStart, "helper"), "worker_id")
			helperStart, _ := f.startAgentOf(t, helper)
			f.waitAgent(t, team, webv1.AgentState_AGENT_STATE_IDLE)
			var request string
			if c.asks {
				request = partThreeAText(f.succeeded(t, helperStart, "asked"), "request_id")
				f.waitAgent(t, helper, webv1.AgentState_AGENT_STATE_IDLE)
			}
			f.twoPasses(t)
			if f.stops(t) != "" {
				t.Fatal("A helper was stopped while its step went on.")
			}
			f.limitAgents(t, 1)
			f.release(t, start, "report")
			f.waitAgent(t, team, webv1.AgentState_AGENT_STATE_STOPPED)
			f.waitAgent(t, lead, webv1.AgentState_AGENT_STATE_STOPPED)
			f.twoPasses(t)
			state := scalar[string](t, f.db, "SELECT state FROM agents WHERE id = $1", helper)
			if want := map[bool]string{true: "idle", false: "working"}[c.asks]; state != want || f.stops(t) != "done done" {
				t.Fatalf("The helper is %s with the stops %q, want %s.", state, f.stops(t), want)
			}
			if c.asks {
				f.waitRun(t, project.GetProjectId(), "the step that waits for the answer", queueSays("waits for the owner's answer"))
				requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
				if _, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: request, Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}}); err != nil {
					t.Fatalf("The owner could not answer the helper: %v", err)
				}
			} else {
				f.release(t, helperStart, "work")
			}
			f.waitAgent(t, helper, webv1.AgentState_AGENT_STATE_STOPPED)
			f.waitRun(t, project.GetProjectId(), "the end of the run", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
			f.waitFoldersBack(t)
		})
	}
}

// waitFoldersBack waits until no agent holds a folder and no folder is kept for a run.
func (f *workflowsFixture) waitFoldersBack(t *testing.T) {
	t.Helper()
	waitFor(t, sprintSixWait, "the folders that are given back", func() bool {
		return scalar[int](t, f.db, "SELECT count(*) FROM agents a LEFT JOIN workflow_assignments w ON w.agent_id = a.id WHERE a.holds_folder OR w.folder_kept") == 0
	})
}

// The owner stops the agent of the second step, so the run stays open. The folder of the first step stays
// with the archived project, and it is given back when the owner deletes the project.
func TestWorkflowDeletedProjectGivesItsFoldersBack(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.limitAgents(t, 1)
	f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "two", Name: "Two", Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)},
		Steps: append(oneStep("main"), &webv1.WorkflowStep{Id: "more", Name: "More", Agent: "main", After: []string{"do"}, Instructions: "Go on."})})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {{Where: "where"}, returnResult("result", "Done."), sevenText("Finished")}, "More": {sevenWait("end")}})
	project := f.create(t, "two", "Two steps", true)
	start, _ := f.startAgentOf(t, project.GetLeadAgentId())
	folder := f.where(t, start, "where").Folder
	run := f.waitRun(t, project.GetProjectId(), "the second step", stepIs("more", stepWorking, 1))
	second := runStep(run, "more").GetAgentId()
	f.startAgentOf(t, second)
	f.stopAgent(t, second)
	f.waitAgent(t, second, webv1.AgentState_AGENT_STATE_STOPPED)
	if _, err := f.projects.ArchiveProject(t.Context(), partThreeBKeyed(&webv1.ArchiveProjectRequest{ProjectId: project.GetProjectId()})); err != nil {
		t.Fatal(err)
	}
	f.twoPasses(t)
	if !scalar[bool](t, f.db, "SELECT bool_or(folder_kept) FROM workflow_assignments") {
		t.Fatal("The server released the archived project's folders before deletion.")
	}
	if _, err := os.Stat(folder); err != nil {
		t.Fatalf("The folder of an archived project is gone: %v", err)
	}
	if _, err := f.projects.DeleteProject(t.Context(), partThreeBKeyed(&webv1.DeleteProjectRequest{ProjectId: project.GetProjectId()})); err != nil {
		t.Fatal(err)
	}
	f.waitFoldersBack(t)
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Fatalf("The clean folder of the deleted project is still there: %v", err)
	}
}
