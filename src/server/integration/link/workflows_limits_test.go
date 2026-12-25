package linktest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// starterProfile is a custom profile that can start others.
func starterProfile(id, prompt string) *webv1.AgentProfile {
	return &webv1.AgentProfile{Id: id, Name: "Profile " + id, Purpose: "Works in a test", Label: "Tester", Prompt: prompt,
		Tools:       []string{"start_worker", "read_worker", "return_result"},
		Permissions: []string{"repository.read", "repository.write", "agents.start", "result.return"}}
}

func helperStart(result, task string) sprintSevenAction {
	return sevenCall(sprintSevenCall{Tool: "start_worker", Result: result,
		Arguments: sprintSevenStartArguments("builder", task, map[string]any{"agent": "helper"})})
}

func oneStep(agent string) []*webv1.WorkflowStep {
	return []*webv1.WorkflowStep{{Id: "do", Name: "Do", Agent: agent, Instructions: "Do the work."}}
}

func (f *workflowsFixture) helpers(t *testing.T, projectID string) []string {
	t.Helper()
	return strings.Fields(scalar[string](t, f.db, "SELECT coalesce(string_agg(id, ' ' ORDER BY created_at, id), '') FROM agents WHERE project_id = $1 AND started_by_agent_id IS NOT NULL", projectID))
}

// A run holds at most the agents that its workflow allows. A start above the limit waits with a
// reason that the run view shows. The same start asked for again waits once. The server is started
// again while the start waits, and the start begins by itself when a place is free.
func TestWorkflowQueueOfARun(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Start your helpers."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "pair", Name: "Pair", AgentLimit: 2, Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{
		ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} }), ownPlace("helper", "starter", nil),
	}})
	f.plan7 = func(n int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if n == 0 {
			config.Turns = [][]sprintSevenAction{{helperStart("one", "Task one"), helperStart("two", "Task two"), helperStart("again", "Task two"),
				sevenWait("end")}}
		} else {
			config.Turns = [][]sprintSevenAction{{sevenWait("end")}}
		}
		return config
	}
	project := f.create(t, "pair", "A pair of agents", true)
	leadStart, _ := f.startAgentOf(t, project.GetLeadAgentId())
	first := partThreeAText(f.succeeded(t, leadStart, "one"), "worker_id")
	second, again := f.succeeded(t, leadStart, "two"), f.succeeded(t, leadStart, "again")
	if id := partThreeAText(second, "queued_start_id"); id == "" || id != partThreeAText(again, "queued_start_id") || partThreeAText(second, "worker_id") != "" {
		t.Fatalf("The second start answered %v and its repetition %v, want one waiting start.", second, again)
	}
	const reason = "The run has 2 agents, which is its limit."
	run := f.runOf(t, project.GetProjectId())
	if len(run.GetQueue()) != 1 || run.GetQueue()[0].GetReason() != reason || partThreeAText(second, "waits_because") != reason ||
		run.GetAgentLimit() != 2 || run.GetAgentsNow() != 2 {
		t.Fatalf("The run view shows the queue %v, with %d agents of %d.", run.GetQueue(), run.GetAgentsNow(), run.GetAgentLimit())
	}

	f.server.Restart(t)
	f.waitRun(t, project.GetProjectId(), "the waiting start after the restart", func(run *webv1.WorkflowRun) bool { return len(run.GetQueue()) == 1 })
	if got := f.helpers(t, project.GetProjectId()); !slices.Equal(got, []string{first}) {
		t.Fatalf("The restart started %q, want the first helper alone.", got)
	}
	f.stopAgent(t, first)
	f.waitRun(t, project.GetProjectId(), "the waiting start to begin", func(run *webv1.WorkflowRun) bool {
		return len(run.GetQueue()) == 0 && run.GetAgentsNow() == 2
	})
	helpers := f.helpers(t, project.GetProjectId())
	if len(helpers) != 2 {
		t.Fatalf("The project has the helpers %q, want the waiting start to begin once.", helpers)
	}
	if _, start := f.startAgentOf(t, helpers[1]); start.GetGoal() != "Task two" {
		t.Fatalf("The start that waited began with %q.", start.GetGoal())
	}
}

// Two leads of one run ask for its last place at the same time. Exactly one gets it, and the other
// start waits.
func TestWorkflowTwoLeadsRaceForOnePlace(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Start your helpers."))
	lead := func(id string) *webv1.WorkflowAgent {
		return ownPlace(id, "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} })
	}
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "race", Name: "Race", AgentLimit: 4, Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{
		ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"left", "right"} }), lead("left"), lead("right"), ownPlace("helper", "starter", nil),
	}})
	startLead := func(place string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: "start_worker", Result: place, Arguments: sprintSevenStartArguments("team_lead", "Lead the "+place+" side", map[string]any{"agent": place})})
	}
	f.plan7 = func(n int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch {
		case n == 0:
			config.Turns = [][]sprintSevenAction{{startLead("left"), startLead("right"), sevenWait("end")}}
		case strings.HasPrefix(start.GetGoal(), "Lead the "):
			config.Turns = [][]sprintSevenAction{{sevenWait("go"), helperStart("helper", "Help with "+start.GetGoal()), sevenWait("end")}}
		default:
			config.Turns = [][]sprintSevenAction{{sevenWait("end")}}
		}
		return config
	}
	project := f.create(t, "race", "Two leads", true)
	mainStart, _ := f.startAgentOf(t, project.GetLeadAgentId())
	var starts []string
	for _, side := range []string{"left", "right"} {
		start, _ := f.startAgentOf(t, partThreeAText(f.succeeded(t, mainStart, side), "worker_id"))
		starts = append(starts, start)
	}
	for _, start := range starts {
		if err := os.WriteFile(f.marker(start, "go"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	started, waiting := 0, 0
	for _, start := range starts {
		reply := f.succeeded(t, start, "helper")
		if partThreeAText(reply, "worker_id") != "" {
			started++
		}
		if partThreeAText(reply, "queued_start_id") != "" {
			waiting++
		}
	}
	if started != 1 || waiting != 1 {
		t.Fatalf("Of the two starts %d began and %d wait, want one of each.", started, waiting)
	}
	if n := scalar[int](t, f.db, "SELECT count(*) FROM workflow_reservations WHERE released_at IS NULL"); n != 4 {
		t.Fatalf("The run holds %d places, want its limit of 4.", n)
	}
}

// Two runs share the agents of one machine. The capacity of the machine is no limit of a run, and the
// reason says so. The start begins when the other run ends its helper.
func TestWorkflowRunsShareAMachine(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Start your helpers."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "pair", Name: "Pair", AgentLimit: 5, Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{
		ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} }), ownPlace("helper", "starter", nil),
	}})
	if _, err := f.page.SetRunnerAgentLimit(t.Context(), partThreeBKeyed(&webv1.SetRunnerAgentLimitRequest{Id: f.id, Limit: 3})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, sprintSixWait, "the machine's new limit", func() bool {
		return waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE).GetAgentLimit() == 3
	})
	f.plan7 = func(n int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if strings.Contains(start.GetGoal(), "Your step is Do.") {
			config.Turns = [][]sprintSevenAction{{sevenWait("go"), helperStart("helper", "Help"), sevenWait("end")}}
		} else {
			config.Turns = [][]sprintSevenAction{{sevenWait("end")}}
		}
		return config
	}
	one, two := f.create(t, "pair", "The first run", true), f.create(t, "pair", "The second run", true)
	oneStart, _ := f.startAgentOf(t, one.GetLeadAgentId())
	twoStart, _ := f.startAgentOf(t, two.GetLeadAgentId())
	f.release(t, oneStart, "go")
	helper := partThreeAText(f.succeeded(t, oneStart, "helper"), "worker_id")
	f.release(t, twoStart, "go")
	if reply := f.succeeded(t, twoStart, "helper"); !strings.Contains(partThreeAText(reply, "waits_because"), "The machine already runs") {
		t.Fatalf("The start on the full machine answered %v, want a waiting start that names the machine.", reply)
	}
	f.stopAgent(t, helper)
	f.waitRun(t, two.GetProjectId(), "the helper of the second run", func(run *webv1.WorkflowRun) bool {
		return len(run.GetQueue()) == 0 && run.GetAgentsNow() == 2
	})
}

// The owner edits and revokes a profile while a run works with it. The edit reaches new runs only. The
// revocation stops the agent also when its machine is away: the machine hears it when it connects.
// The waiting start is cancelled, the work of the agent stays, and it is not resumed.
func TestWorkflowRevocationWithTheMachineAway(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Start your helpers."))
	f.saveProfile(t, 0, starterProfile("aide", "The first text of the aide."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "pair", Name: "Pair", AgentLimit: 2, Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{
		ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} }), ownPlace("helper", "aide", nil),
	}})
	f.plan7 = func(n int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch {
		case n == 0:
			config.Turns = [][]sprintSevenAction{{sevenWait("go"), helperStart("one", "Task one"), helperStart("two", "Task two"),
				sevenWait("later"), helperStart("three", "Task three"), sevenWait("end")}}
		case start.GetGoal() == "Task one":
			config.Turns = [][]sprintSevenAction{{{Where: "where"}, sevenWait("end")}}
		}
		return config
	}
	project := f.create(t, "pair", "An edited profile", true)
	leadStart, _ := f.startAgentOf(t, project.GetLeadAgentId())
	f.saveProfile(t, 1, starterProfile("aide", "The second text of the aide."))
	f.release(t, leadStart, "go")
	helper := partThreeAText(f.succeeded(t, leadStart, "one"), "worker_id")
	f.succeeded(t, leadStart, "two")
	helperStartID, _ := f.startAgentOf(t, helper)
	if text := f.instructionsOf(t, helper); !strings.Contains(text, "The first text of the aide.") || strings.Contains(text, "The second text") {
		t.Fatal("A run that was open got the later text of the profile.")
	}
	folder := f.where(t, helperStartID, "where").Folder
	if err := os.WriteFile(folder+"/unsaved.txt", []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	ref := globalRef(webv1.DefinitionKind_DEFINITION_KIND_AGENT, "aide")
	definition, err := f.flows.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: ref}))
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range definition.Msg.GetVersions() {
		if want := map[uint32]uint32{1: 1, 2: 0}[version.GetVersion()]; version.GetRunningAgents() != want {
			t.Fatalf("Version %d shows %d running agents, want %d.", version.GetVersion(), version.GetRunningAgents(), want)
		}
	}

	f.cut(t)
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
	f.decide(t, ref, 1, webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE)
	run := f.waitRun(t, project.GetProjectId(), "the revocation in the run view", func(run *webv1.WorkflowRun) bool { return len(run.GetQueue()) == 0 })
	if !slices.ContainsFunc(run.GetDiagnostics(), func(d *webv1.WorkflowDiagnostic) bool {
		return d.GetAgent() == "helper" && strings.Contains(d.GetSentence(), "revoked version 1") && d.GetResolver() == "the owner"
	}) {
		t.Fatalf("The run view does not say that the profile was revoked: %v", run.GetDiagnostics())
	}
	waitFor(t, sprintSixWait, "the stored stop of the agent", func() bool { return f.stopIntents(t, helper) == 1 })
	f.reopen(t)
	f.log.wait(t, sprintSixWait, "the revoked agent to stop", helper, func(a *webv1.Agent) bool { return a.GetState() == webv1.AgentState_AGENT_STATE_STOPPED })
	if text, err := os.ReadFile(folder + "/unsaved.txt"); err != nil || string(text) != "kept" {
		t.Fatalf("The worktree of the stopped agent lost its work: %v", err)
	}
	if latest := f.log.latest(project.GetLeadAgentId()); latest.GetState() != webv1.AgentState_AGENT_STATE_WORKING {
		t.Fatalf("The lead, whose profile was not revoked, is %s.", latest.GetState())
	}
	f.release(t, leadStart, "later")
	if record := f.record(t, leadStart, "three"); !record.refused() || !strings.Contains(record.text(), "revoked") {
		t.Fatalf("A new start under the revoked version was answered with %s.", record.Result)
	}
	if _, err := f.agents.SendMessage(t.Context(), partThreeBKeyed(&webv1.SendMessageRequest{AgentId: helper, Text: "Go on."})); err == nil {
		if n := scalar[int](t, f.db, "SELECT count(*) FROM agents WHERE id = $1 AND state NOT IN ('stopped', 'failed')", helper); n != 0 {
			t.Fatal("The agent under the revoked version was resumed.")
		}
	}
	if n := len(f.helpers(t, project.GetProjectId())); n != 1 {
		t.Fatalf("The project has %d helpers, want the stopped one alone.", n)
	}
}

// The run allows one agent, and the second step has the place. The owner starts the stopped agent of the
// first step again, which worked in the run itself or in a run that the step started and that finished. The
// start is refused with the limit before anything begins, and the agent keeps its session and its folder. It
// starts on that session once the place is free, and again by itself after a restart of the machine.
func TestWorkflowLimitHoldsForAFinishedStep(t *testing.T) {
	t.Parallel()
	for name, below := range map[string]bool{"a step of the run": false, "a finished run below": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			limitHoldsForAFinishedStep(t, below)
		})
	}
}

func limitHoldsForAFinishedStep(t *testing.T, below bool) {
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Do your step."))
	firstSteps, full := oneStep("main"), "The run has 1 agent, which is its limit."
	if below {
		f.saveWorkflow(t, 0, &webv1.Workflow{Id: "inner", Name: "Inner", Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)}, Steps: firstSteps})
		firstSteps, full = []*webv1.WorkflowStep{startsWorkflow("do", "Do", "inner")}, "The run above this run has 1 agent, which is its limit."
	}
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "turns", Name: "Turns", AgentLimit: 1, Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)},
		Steps: append(firstSteps, &webv1.WorkflowStep{Id: "more", Name: "More", Agent: "main", After: []string{"do"}, Instructions: "Go on."},
			&webv1.WorkflowStep{Id: "accept", Name: "Accept", Decision: true, After: []string{"more"}})})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {{Where: "where"}, returnResult("result", "Done."), sevenText("Finished")},
		"More": {sevenWait("go"), returnResult("result", "Done."), sevenText("Finished")}})
	steps := f.plan7
	f.plan7 = func(n int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := steps(n, id, start)
		config.SessionID = "turns-" + start.GetAgentId()
		config.Sessions = []string{config.SessionID}
		if start.GetResumeSessionId() != "" {
			config.Turns = [][]sprintSevenAction{{sevenWait("end")}}
		}
		return config
	}
	project := f.create(t, "turns", "One at a time", true)
	first := project.GetLeadAgentId()
	start, _ := f.startAgentOf(t, first)
	folder := f.where(t, start, "where").Folder
	second := runStep(f.waitRun(t, project.GetProjectId(), "the second step", stepIs("more", stepWorking, 1)), "more").GetAgentId()
	secondStart, _ := f.startAgentOf(t, second)
	f.waitAgent(t, first, webv1.AgentState_AGENT_STATE_STOPPED)
	stored := func() string {
		return scalar[string](t, f.db, "SELECT state || ' ' || start_id || ' ' || session_id || ' ' || coalesce(worktree_path, '') FROM agents WHERE id = $1", first)
	}
	starts := func() int {
		return scalar[int](t, f.db, "SELECT count(*) FROM link_commands WHERE action = 'start_agent'")
	}
	before, count := stored(), starts()
	_, err := f.agents.ResumeAgent(t.Context(), partThreeBKeyed(&webv1.ResumeAgentRequest{AgentId: first, Text: new("Is it done?")}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), full) {
		t.Fatalf("The start over the limit was answered with %v.", err)
	}
	if now := stored(); now != before || starts() != count {
		t.Fatalf("The refused start changed the agent from %q to %q, with %d starts after %d.", before, now, starts(), count)
	}
	f.release(t, secondStart, "go")
	f.waitAgent(t, second, webv1.AgentState_AGENT_STATE_STOPPED)
	if _, err := f.agents.ResumeAgent(t.Context(), partThreeBKeyed(&webv1.ResumeAgentRequest{AgentId: first, Text: new("Is it done?")})); err != nil {
		t.Fatalf("The start with a free place was refused: %v", err)
	}
	f.waitAgent(t, first, webv1.AgentState_AGENT_STATE_WORKING)
	if text := fileText(filepath.Join(folder, ".git")); text == "missing" {
		t.Error("The agent lost its folder.")
	}

	// The machine restarts, and Studio starts the agent again on the place that it holds.
	start, _ = f.startAgentOf(t, first)
	keeper, guard := survivalKeeperOf(t, f.opts.StateDir, start), survivalGuard(t, f.opts.StateDir, start)
	f.run.stop(t)
	_ = unix.Kill(keeper.KeeperPID, unix.SIGKILL)
	_ = unix.Kill(guard.SupervisorPID, unix.SIGKILL)
	_ = unix.Kill(-guard.GroupID, unix.SIGKILL)
	survivalNewBoot(t, f.opts.StateDir)
	f.run = startRunner(t, f.opts)
	f.leg = f.nextWelcomed(t, "the stream of the runner after the restart of the machine")
	waitFor(t, sprintSixWait, "the agent to start again", func() bool {
		id, _ := f.startAgentOf(t, first)
		return id != start
	})
	f.waitAgent(t, first, webv1.AgentState_AGENT_STATE_WORKING)
	if n := scalar[int](t, f.db, "SELECT count(*) FROM workflow_reservations WHERE resource = 'agent' AND released_at IS NULL"); n != 1 {
		t.Errorf("The run holds %d places, want one.", n)
	}

	// Its turn ends. The server ends the agent of a step of the open run. The agent whose run finished before the
	// owner started it again stays, because the owner can be typing in its terminal.
	// The lead of a project always stays, so the other agent leads here.
	execute(t, f.db, "UPDATE projects SET lead_agent_id = $1", second)
	again, _ := f.startAgentOf(t, first)
	f.release(t, again, "end")
	if !below {
		f.waitAgent(t, first, webv1.AgentState_AGENT_STATE_STOPPED)
		return
	}
	f.waitAgent(t, first, webv1.AgentState_AGENT_STATE_IDLE)
	time.Sleep(7 * time.Second) // The queue looks for finished agents every three seconds.
	if state := scalar[string](t, f.db, "SELECT state FROM agents WHERE id = $1 AND NOT EXISTS (SELECT 1 FROM agent_stop_intents i WHERE i.agent_id = agents.id)", first); state != "idle" {
		t.Errorf("The agent of the finished run is %q.", state)
	}
}
