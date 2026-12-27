package linktest

import (
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

const stepQueued = webv1.WorkflowStepState_WORKFLOW_STEP_STATE_QUEUED

func (f *workflowsFixture) limitAgents(t *testing.T, limit uint32) {
	t.Helper()
	if _, err := f.page.SetRunnerAgentLimit(t.Context(), partThreeBKeyed(&webv1.SetRunnerAgentLimitRequest{Id: f.id, Limit: limit})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, sprintSixWait, "the machine's new limit", func() bool {
		return waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE).GetAgentLimit() == limit
	})
}

func (f *workflowsFixture) waitAgent(t *testing.T, agentID string, state webv1.AgentState) *webv1.Agent {
	t.Helper()
	return f.log.wait(t, sprintSixWait, "the agent in the state "+state.String(), agentID, func(a *webv1.Agent) bool { return a.GetState() == state })
}

// The machine runs one agent. The first start of a second project waits with its reason, also through
// a restart of the server, and begins by itself when the run of the first project ended, because the
// server then stops the idle lead of that run. The list of projects shows where each run is.
func TestWorkflowFirstStartWaitsForAPlace(t *testing.T) {
	t.Parallel()
	for name, withRepository := range map[string]bool{"repository": true, "no repository": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newWorkflowsFixture(t)
			f.saveProfile(t, 0, starterProfile("starter", "Work."))
			f.saveWorkflow(t, 0, &webv1.Workflow{Id: "one", Name: "One", Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)}})
			f.limitAgents(t, 1)
			f.stepTurns(map[string][]sprintSevenAction{"Do": {sevenWait("go"), returnResult("result", "Done."), sevenText("the end")}})
			one := f.create(t, "one", "The first project", true)
			first, _ := f.startAgentOf(t, one.GetLeadAgentId())
			two := f.create(t, "one", "The second project", withRepository)
			waits := func(run *webv1.WorkflowRun) bool {
				return len(run.GetQueue()) == 1 && strings.Contains(run.GetQueue()[0].GetReason(), "The machine has reached its agent limit") &&
					run.GetQueue()[0].GetWork() == "Do" && runStep(run, "do").GetState() == stepQueued && run.GetAgentsNow() == 0
			}
			run := f.waitRun(t, two.GetProjectId(), "the first start that waits", waits)
			if shown := waitForProject(t, f, two.GetProjectId()).GetRun(); shown.GetStepName() != "Do" || shown.GetStepState() != stepQueued {
				t.Fatalf("The list shows the waiting project at %v.", shown)
			}
			f.server.Restart(t)
			f.waitRun(t, two.GetProjectId(), "the waiting start after the restart", waits)
			if n := scalar[int](t, f.db, "SELECT count(*) FROM agents WHERE start_id IS NOT NULL"); n != 1 {
				t.Fatalf("%d agents started on the machine for one.", n)
			}
			f.release(t, first, "go")
			f.waitAgent(t, one.GetLeadAgentId(), webv1.AgentState_AGENT_STATE_STOPPED)
			second, command := f.startAgentOf(t, two.GetLeadAgentId())
			if !strings.Contains(command.GetGoal(), "The second project") || runStep(run, "do").GetAttempt() != 1 {
				t.Fatalf("The start that waited began with %q.", command.GetGoal())
			}
			f.waitRun(t, two.GetProjectId(), "the started step", func(run *webv1.WorkflowRun) bool {
				return len(run.GetQueue()) == 0 && stepIs("do", stepWorking, 1)(run) && run.GetAgentsNow() == 1
			})
			f.release(t, second, "go")
			f.waitRun(t, two.GetProjectId(), "the end of the second run", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
			f.waitAgent(t, two.GetLeadAgentId(), webv1.AgentState_AGENT_STATE_STOPPED)
			for _, project := range []string{one.GetProjectId(), two.GetProjectId()} {
				if shown := waitForProject(t, f, project).GetRun(); shown.GetState() != runFinished || shown.GetStepName() != "" {
					t.Fatalf("The list shows the finished project at %v.", shown)
				}
			}
			if n := scalar[int](t, f.db, "SELECT count(*) FROM link_commands WHERE action = 'start_agent'"); n != 2 {
				t.Fatalf("The two projects made %d starts.", n)
			}
		})
	}
}

// The repository agent of a repository waits for the machine too, and holds the folder only from its
// start.
func TestRepositoryAgentWaitsForAPlace(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Work."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "one", Name: "One", Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)}})
	f.limitAgents(t, 1)
	f.stepTurns(nil)
	one := f.create(t, "one", "The first project", true)
	f.startAgentOf(t, one.GetLeadAgentId())
	reply, err := f.projects.CreateProject(t.Context(), partThreeBKeyed(&webv1.CreateProjectRequest{RunnerId: f.id, Goal: "Look after the repository", Harness: "claude",
		SignInId: &f.claudeAccount, RepositoryId: f.repositoryID, Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY}))
	if err != nil {
		t.Fatalf("The repository agent was refused on the full machine: %v", err)
	}
	f.waitRun(t, reply.Msg.GetProjectId(), "the waiting repository agent", func(run *webv1.WorkflowRun) bool { return len(run.GetQueue()) == 1 })
	if held := scalar[string](t, f.db, "SELECT coalesce(string_agg(held_by_agent_id, ' '), '') FROM repository_folders"); held != "" {
		t.Fatalf("The waiting repository agent holds a folder: %s", held)
	}
	f.stopAgent(t, one.GetLeadAgentId())
	f.startAgentOf(t, reply.Msg.GetLeadAgentId())
	f.waitRun(t, reply.Msg.GetProjectId(), "the start", func(run *webv1.WorkflowRun) bool { return len(run.GetQueue()) == 0 })
	if held := scalar[string](t, f.db, "SELECT coalesce(string_agg(held_by_agent_id, ' '), '') FROM repository_folders"); held != reply.Msg.GetLeadAgentId() {
		t.Fatalf("The folder is held by %q, want the repository agent.", held)
	}
}

// The owner takes a first start out of the queue, stops the agent that waits, or archives its project.
// Each ends the waiting start. The step can then begin again, and the new agent has the same place.
func TestWorkflowFirstStartIsCancelled(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Work."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "one", Name: "One", Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)}})
	f.limitAgents(t, 1)
	f.stepTurns(nil)
	busy := f.create(t, "one", "The busy project", true)
	f.startAgentOf(t, busy.GetLeadAgentId())
	var projects []*webv1.CreateProjectResponse
	for _, way := range []string{"cancel", "stop", "archive"} {
		project := f.create(t, "one", "Ended by "+way, true)
		run := f.waitRun(t, project.GetProjectId(), "the waiting start", func(run *webv1.WorkflowRun) bool { return len(run.GetQueue()) == 1 })
		var err error
		switch way {
		case "cancel":
			_, err = f.flows.CancelQueuedStart(t.Context(), partThreeBKeyed(&webv1.CancelQueuedStartRequest{Id: run.GetQueue()[0].GetId()}))
		case "stop":
			f.stopAgent(t, project.GetLeadAgentId())
		case "archive":
			_, err = f.projects.ArchiveProject(t.Context(), partThreeBKeyed(&webv1.ArchiveProjectRequest{ProjectId: project.GetProjectId()}))
		}
		if err != nil {
			t.Fatalf("The %s was refused: %v", way, err)
		}
		f.waitAgent(t, project.GetLeadAgentId(), webv1.AgentState_AGENT_STATE_STOPPED)
		run = f.waitRun(t, project.GetProjectId(), "the end of the waiting start", func(run *webv1.WorkflowRun) bool { return len(run.GetQueue()) == 0 })
		if way != "archive" && (!stepIs("do", stepBlocked, 1)(run) || !runStep(run, "do").GetCanStartAgain()) {
			t.Fatalf("After the %s the step is %v.", way, runStep(run, "do"))
		}
		projects = append(projects, project)
	}
	f.stopAgent(t, busy.GetLeadAgentId())
	f.waitAgent(t, busy.GetLeadAgentId(), webv1.AgentState_AGENT_STATE_STOPPED)
	if n := scalar[int](t, f.db, "SELECT count(*) FROM link_commands WHERE action = 'start_agent'"); n != 1 {
		t.Fatalf("A cancelled start began: %d starts.", n)
	}
	if err := f.retryStep(t, f.runOf(t, projects[0].GetProjectId()), "do", 1); err != nil {
		t.Fatal(err)
	}
	run := f.waitRun(t, projects[0].GetProjectId(), "the second attempt", stepIs("do", stepWorking, 2))
	if _, command := f.startAgentOf(t, runStep(run, "do").GetAgentId()); !strings.Contains(command.GetGoal(), "Ended by cancel") {
		t.Fatalf("The second attempt began with %q.", command.GetGoal())
	}
}

// Starts that wait for a machine that is away keep no start of another machine from its turn, however
// many they are. The owner's stop of the agent that asked for them ends all of them, and then their project can
// be archived.
func TestWorkflowQueueOfAnotherMachineHoldsNothingBack(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Start your helpers."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "pair", Name: "Pair", AgentLimit: 2, Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{
		ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} }), ownPlace("helper", "starter", nil)}})
	f.stepTurns(map[string][]sprintSevenAction{"Do": {helperStart("one", "Task one"), helperStart("two", "Task two"), sevenWait("end")}})
	busy := f.create(t, "pair", "The busy project", true)
	start, _ := f.startAgentOf(t, busy.GetLeadAgentId())
	helper := partThreeAText(f.succeeded(t, start, "one"), "worker_id")
	f.succeeded(t, start, "two")
	away := f.create(t, "pair", "The project of the other machine", true)
	awayStart, _ := f.startAgentOf(t, away.GetLeadAgentId())
	awayHelper := partThreeAText(f.succeeded(t, awayStart, "one"), "worker_id")
	f.succeeded(t, awayStart, "two")
	const waiting = "SELECT count(*) FROM workflow_queued_starts q JOIN workflow_runs r ON r.id = q.run_id WHERE q.state = 'waiting' AND r.project_id = $1"
	execute(t, f.db, `INSERT INTO machines SELECT (jsonb_populate_record(NULL::machines, to_jsonb(m) || jsonb_build_object('id', '00000000-0000-7000-8000-000000000001', 'name', 'Away', 'token_id', 'away'))).* FROM machines m WHERE id = $1`, f.id)
	execute(t, f.db, `INSERT INTO workflow_queued_starts SELECT (jsonb_populate_record(NULL::workflow_queued_starts, to_jsonb(q) || jsonb_build_object(
'id', 'away-' || i, 'work', 'text:' || i, 'machine_id', '00000000-0000-7000-8000-000000000001', 'queued_at', now() - interval '1 hour'))).*
FROM workflow_queued_starts q JOIN workflow_runs r ON r.id = q.run_id CROSS JOIN generate_series(1, 700) i WHERE q.state = 'waiting' AND r.project_id = $1`, away.GetProjectId())
	if n := scalar[int](t, f.db, waiting, away.GetProjectId()); n != 701 {
		t.Fatalf("%d starts wait, want 701.", n)
	}
	f.stopAgent(t, helper)
	f.waitRun(t, busy.GetProjectId(), "the start on the machine that is here", func(run *webv1.WorkflowRun) bool { return len(run.GetQueue()) == 0 && run.GetAgentsNow() == 2 })
	for _, id := range []string{away.GetLeadAgentId(), awayHelper} {
		f.stopAgent(t, id)
		f.waitAgent(t, id, webv1.AgentState_AGENT_STATE_STOPPED)
	}
	if n := scalar[int](t, f.db, waiting, away.GetProjectId()); n != 0 {
		t.Fatalf("%d starts wait after the stop of the agent that asked for them.", n)
	}
	if n := scalar[int](t, f.db, `SELECT count(*) FROM workflow_queued_starts q JOIN workflow_runs r ON r.id = q.run_id
WHERE q.state = 'cancelled' AND q.reason = 'The owner stopped the agent that asked for it.' AND r.project_id = $1`, away.GetProjectId()); n != 701 {
		t.Fatalf("%d starts keep the owner's stop as their reason, want 701.", n)
	}
	if _, err := f.projects.ArchiveProject(t.Context(), partThreeBKeyed(&webv1.ArchiveProjectRequest{ProjectId: away.GetProjectId()})); err != nil {
		t.Fatal(err)
	}
	if n := scalar[int](t, f.db, waiting, away.GetProjectId()); n != 0 {
		t.Fatalf("%d starts of the stopped project wait.", n)
	}
}

// The model of the first step is no model of the machine. The refusal names the step, the profile, the
// model, the machine and who can change it.
func TestWorkflowNamesTheModelThatTheMachineLacks(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	f.saveProfile(t, 0, starterProfile("starter", "Work."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "one", Name: "One", Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{ownPlace("main", "starter", nil)}})
	f.waitChoice(t)
	model, effort := "no-such-model", "high"
	_, err := f.projects.CreateProject(t.Context(), partThreeBKeyed(&webv1.CreateProjectRequest{RunnerId: f.id, Goal: "Work", Harness: "claude", SignInId: &f.claudeAccount,
		ModelId: &model, EffortId: &effort, WorkflowId: "one", RepositoryId: f.repositoryID}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("The model was answered with %v.", err)
	}
	for _, part := range []string{"The step Do cannot begin", "Profile starter", "The machine does not offer claude with the model " + model + " with the effort " + effort + ".", "The owner can"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("The refusal %q does not name %q.", err, part)
		}
	}
	// A machine without the harness is named as the cause, and not the model.
	if _, err := f.db.Exec(t.Context(), "UPDATE harness_choices SET present = false, result = NULL WHERE machine_id = $1 AND harness = 'claude'", f.id); err != nil {
		t.Fatal(err)
	}
	_, err = f.projects.CreateProject(t.Context(), partThreeBKeyed(&webv1.CreateProjectRequest{RunnerId: f.id, Goal: "Work", Harness: "claude", SignInId: &f.claudeAccount,
		WorkflowId: "one", RepositoryId: f.repositoryID}))
	if err == nil || !strings.Contains(err.Error(), "The step Do cannot begin") || !strings.Contains(err.Error(), "Claude Code is not installed on the machine.") {
		t.Errorf("Without the harness the refusal is %v.", err)
	}
}

// A run shows the profile that it pinned, also after a later version, and also for a shipped profile
// whose prompt the owner had changed when the run began.
func TestWorkflowRunShowsTheProfileItUses(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	read := func(project, place string) *webv1.GetRunProfileResponse {
		t.Helper()
		reply, err := f.flows.GetRunProfile(t.Context(), connect.NewRequest(&webv1.GetRunProfileRequest{RunId: f.runOf(t, project).GetId(), Agent: place}))
		if err != nil {
			t.Fatal(err)
		}
		return reply.Msg
	}
	projectID, _, _ := f.oneAgentAtWork(t)
	f.saveProfile(t, 1, starterProfile("starter", "A later prompt."))
	if got := read(projectID, "main"); got.GetProfile().GetPrompt() != "Work." || got.GetVersion() != 1 || got.GetRef().GetId() != "starter" {
		t.Fatalf("The run shows %v.", got)
	}
	text := "The owner's text of the builder."
	files := lgtmv1connect.NewAgentFilesServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := files.SaveRoleText(t.Context(), partThreeBKeyed(&webv1.SaveRoleTextRequest{Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Text: &text})); err != nil {
		t.Fatal(err)
	}
	loop := f.create(t, "build-loop", "Build a page", true)
	if _, err := files.SaveRoleText(t.Context(), partThreeBKeyed(&webv1.SaveRoleTextRequest{Role: webv1.AgentRole_AGENT_ROLE_BUILDER})); err != nil {
		t.Fatal(err)
	}
	if got := read(loop.GetProjectId(), "builder"); got.GetProfile().GetPrompt() != text {
		t.Fatalf("The run of the shipped workflow shows the prompt %q.", got.GetProfile().GetPrompt())
	}
	_, err := f.flows.GetRunProfile(t.Context(), connect.NewRequest(&webv1.GetRunProfileRequest{RunId: f.runOf(t, projectID).GetId(), Agent: "nobody"}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("An unknown agent was answered with %v.", err)
	}
}

// The owner's revocation reaches every agent in its own write, however many agents that ended hold
// their folder and come first.
func TestWorkflowRevocationReachesEveryAgent(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	_, agent, folder := f.oneAgentAtWork(t)
	f.waitAgent(t, agent, webv1.AgentState_AGENT_STATE_WORKING)
	f.cut(t)
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
	execute(t, f.db, `WITH extra AS (
    INSERT INTO agents SELECT (jsonb_populate_record(NULL::agents, to_jsonb(a) || jsonb_build_object('id', '00000000-0000-7000-8000-' || lpad(i::text, 12, '0'),
        'start_id', '00000000-0000-7000-9000-' || lpad(i::text, 12, '0'), 'holds_folder', true, 'active_turn', NULL, 'name', 'test-' || i, 'role', 'builder', 'task', 'test', 'started_by_agent_id', a.id) ||
        CASE WHEN i <= 120 THEN '{"state": "failed", "failure_reason": "process_not_reported"}'::jsonb ELSE '{"state": "idle"}'::jsonb END)).*
    FROM agents a CROSS JOIN generate_series(1, 240) i WHERE a.id = $1 RETURNING id)
INSERT INTO workflow_assignments SELECT (jsonb_populate_record(NULL::workflow_assignments, to_jsonb(w) || jsonb_build_object('agent_id', extra.id, 'step_id', '', 'attempt', 0))).*
FROM extra CROSS JOIN workflow_assignments w WHERE w.agent_id = $1`, agent)
	f.decide(t, globalRef(webv1.DefinitionKind_DEFINITION_KIND_AGENT, "starter"), 1, webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE)
	if n := scalar[int](t, f.db, "SELECT count(*) FROM agent_stop_intents WHERE keep_checkout"); n != 241 {
		t.Fatalf("The decision stopped %d agents, want 241.", n)
	}
	f.reopen(t)
	// The server settles 241 stops first. On a busy machine that takes longer than the start of one agent.
	f.log.wait(t, 3*sprintSixWait, "the agent to stop after the revocation", agent, func(a *webv1.Agent) bool { return a.GetState() == webv1.AgentState_AGENT_STATE_STOPPED })
	if _, err := os.Stat(folder); err != nil {
		t.Fatalf("The revocation removed the checkout: %v", err)
	}
}
