package linktest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// An idle lead or worker gives its process back and goes on in the same session, with the real server,
// the real runner and the stand-in harness.

const (
	idleSweep = 200 * time.Millisecond
	idleAfter = time.Second
)

type idleFixture struct {
	*partThreeAFixture
}

// newIdleFixture starts agents by a plan that sees how many starts of the agent came before. Every start
// of an agent finds the agent's session.
func newIdleFixture(t *testing.T, plan func(config *sprintSevenConfig, start *linkv1.StartAgent, before int)) *idleFixture {
	t.Helper()
	seven := newSprintSevenFixture(t, lifecycleOptions{server: func(o *servertest.Options) {
		o.Limits.AgentSweep, o.Limits.AgentIdle = idleSweep, idleAfter
	}})
	before := make(map[string]int)
	seven.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := seven.config(id)
		config.SessionID = idleSession(start.GetAgentId())
		config.Sessions = []string{config.SessionID}
		if plan != nil {
			plan(&config, start, before[start.GetAgentId()])
		}
		before[start.GetAgentId()]++
		return config
	}
	configureGovernedLead(t, seven.sprintSixFixture, false)
	return &idleFixture{&partThreeAFixture{sprintSevenFixture: seven,
		work: lgtmv1connect.NewWorkServiceClient(copyProjectHTTPClient(seven.server.HTTPClient), seven.server.URL)}}
}

func idleSession(agentID string) string { return "idle-session-" + agentID }

// released waits until the agent gave the process of the start back.
func (f *idleFixture) released(t *testing.T, agentID, startID string) {
	t.Helper()
	waitFor(t, sprintSixWait, "the idle agent to give its process back", func() bool {
		return scalar[bool](t, f.db, "SELECT start_id = $2 AND coalesce(idle_release, '') = 'released' FROM agents WHERE id = $1", agentID, startID)
	})
	if record, ok := readLifecycleGuardRecord(f.opts.StateDir, startID); ok && record.GroupID > 1 && sprintFiveGroupAlive(record.GroupID) {
		t.Fatal("The process of the released agent still runs.")
	}
	if agent := f.log.latest(agentID); !sprintFiveIdle(agent) || !agent.GetHoldsFolder() || agent.GetStopping() {
		t.Fatalf("The released agent is shown as %s, stopping %t, with its folder %t.", agent.GetState(), agent.GetStopping(), agent.GetHoldsFolder())
	}
}

// woken waits for the agent's next start, which must go on with its session and its assignment.
func (f *idleFixture) woken(t *testing.T, agentID, startID string) string {
	t.Helper()
	waitFor(t, sprintSixWait, "the next start of the agent", func() bool {
		id, _ := f.startAgentOf(t, agentID)
		return id != startID
	})
	next, start := f.startAgentOf(t, agentID)
	if start.GetResumeSessionId() != idleSession(agentID) || start.GetGoal() != "" {
		t.Fatalf("The woken agent opens the session %q with the goal %q.", start.GetResumeSessionId(), start.GetGoal())
	}
	if n := scalar[int](t, f.db, "SELECT count(*) FROM model_policy_assignments WHERE agent_id = $1", agentID); n != 1 {
		t.Fatalf("The woken agent has %d assignments, want its own alone.", n)
	}
	return next
}

// neverEnded fails when the owner saw the agent stop, fail or resume.
func (f *idleFixture) neverEnded(t *testing.T, agentID string) {
	t.Helper()
	for _, agent := range f.log.of(agentID) {
		if agent.GetStopping() || agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED || agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED {
			t.Fatalf("The owner saw the idle agent as %s, stopping %t.", agent.GetState(), agent.GetStopping())
		}
	}
	for _, item := range f.thread(t, agentID) {
		switch item.GetNote().GetKind() {
		case webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_RESUMED, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED:
			t.Fatalf("The thread of the idle agent shows %s.", item.GetNote().GetKind())
		}
	}
}

// prompted waits for the prompts of a start and requires them in order.
func (f *idleFixture) prompted(t *testing.T, startID string, parts ...string) {
	t.Helper()
	f.waitPrompt(t, startID, "the message in the agent's session", parts[len(parts)-1])
	journal := f.journal(t, startID)
	if len(sprintSixCalls(journal, "session/new")) != 0 {
		t.Fatal("The woken agent opened another session.")
	}
	prompts := sprintSixCalls(journal, "session/prompt")
	if len(prompts) != len(parts) {
		t.Fatalf("The session got %d prompts, want %d.", len(prompts), len(parts))
	}
	for i, part := range parts {
		if !strings.Contains(prompts[i].text(t), part) {
			t.Fatalf("The prompt %d is %q, want it to hold %q.", i+1, prompts[i].text(t), part)
		}
	}
}

func TestIdleLeadGoesOnInItsSession(t *testing.T) {
	t.Parallel()
	const goal, message = "Wait for the owner.", "What did you find?"
	f := newIdleFixture(t, nil)
	lead, start, project := f.createLead(t, goal)
	binding := f.idle(t, lead).GetModelSelection().GetContinuationBinding()
	f.released(t, lead, start)

	// A message of the owner with a file wakes the lead, and the lead gives its process back again.
	files := &stageTwoAttachmentFixture{f.sprintSevenFixture, lgtmv1connect.NewAttachmentServiceClient(f.server.HTTPClient, f.server.URL)}
	file := files.upload(t, lead, stageTwoAttachmentFile{name: "notes.txt", declared: "text/plain", data: []byte("notes of the owner")})
	if _, err := files.sendFiles(t, lead, message, file.GetId()); err != nil {
		t.Fatalf("The message to the idle lead was refused: %v", err)
	}
	second := f.woken(t, lead, start)
	f.prompted(t, second, message)
	if journal := f.journal(t, second); !strings.Contains(string(sprintSixCalls(journal, "session/prompt")[0].Params), "notes.txt") {
		t.Fatal("The message lost its file.")
	}
	f.waitThread(t, lead, "the answer in the same thread", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(items, func(i *webv1.ThreadItem) bool { return strings.HasPrefix(i.GetText(), sprintSixAnswer+message) })
	})
	f.released(t, lead, second)

	// A restart of the server in between changes nothing. Two messages keep their order.
	f.server.Restart(t)
	f.leg = f.nextWelcomed(t, "the stream after the restart of the server")
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	for _, text := range []string{"First after the restart.", "Second after the restart."} {
		if _, err := f.message(t, lead, text); err != nil {
			t.Fatalf("The message after the restart was refused: %v", err)
		}
	}
	third := f.woken(t, lead, second)
	f.waitPrompt(t, third, "the second message", "Second after the restart.")
	texts := f.prompts(t, third)
	if !strings.Contains(texts[0], "First after the restart.") {
		t.Fatalf("The messages arrived as %q.", texts)
	}
	f.released(t, lead, third)

	// A post arrives while the machine is away. Its binding names the first start of the lead.
	f.cut(t)
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_OFFLINE)
	const question = "Is the report ready?"
	if _, err := f.work.CreatePost(t.Context(), keyed(&webv1.CreatePostRequest{
		ProjectId: project, ToAgentIds: []string{lead}, Kind: webv1.PostKind_POST_KIND_QUESTION, Text: question, NeedsReply: true,
		Continuations: []*webv1.ModelContinuationBinding{binding},
	})); err != nil {
		t.Fatalf("The post to the idle lead was refused: %v", err)
	}
	time.Sleep(5 * idleSweep)
	if id, _ := f.startAgentOf(t, lead); id != third || !sprintFiveIdle(f.log.latest(lead)) {
		t.Fatal("The lead did not stay idle while its machine was away.")
	}
	f.reopen(t)
	fourth := f.woken(t, lead, third)
	f.prompted(t, fourth, question)
	f.idle(t, lead)
	f.neverEnded(t, lead)
}

// A worker asks its idle lead, the lead answers its idle worker, and the lead then stops the worker, which
// files its report first. Each of them had given its process back.
func TestIdleTeamGoesOn(t *testing.T) {
	t.Parallel()
	t.Run("clean checkout", func(t *testing.T) { idleTeamGoesOn(t, false) })
	t.Run("untracked work", func(t *testing.T) { idleTeamGoesOn(t, true) })
}

func idleTeamGoesOn(t *testing.T, dirty bool) {
	t.Helper()
	const goal, question, answer = "Lead one builder.", "Where is the grammar?", "It is in docs/grammar.md."
	task := "Ask where the grammar is."
	f := newIdleFixture(t, func(config *sprintSevenConfig, start *linkv1.StartAgent, before int) {
		worker := start.GetToolSet() == linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER
		switch {
		case !worker && before == 0:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", task, nil)}),
				sevenText("the lead waits for its builder")}}
		case !worker && before == 1:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "post", Result: "replied", ArgumentsFile: "reply"}),
				sevenWait("stop"),
				sevenCall(sprintSevenCall{Tool: "stop_worker", Result: "stopped", ArgumentsFile: "stop-arguments"}),
				sevenText("the lead stopped its builder")}}
		case worker && before == 0:
			config.Turns = [][]sprintSevenAction{{
				{Where: "where"},
				sevenWait("ask"),
				sevenCall(sprintSevenCall{Tool: "post", Result: "asked", ArgumentsFile: "question"}),
				sevenText("the builder waits for its lead")}}
		case worker && before == 1:
			config.Turns = [][]sprintSevenAction{{{Where: "where"}, sevenText("the builder read the answer")}}
		case worker:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "submit_session_report", Result: "report", Arguments: map[string]any{"no_lesson": "Routine work."}})}}
		}
	})
	settings := lgtmv1connect.NewSettingsServiceClient(f.server.HTTPClient, f.server.URL)
	if _, err := settings.ConfigureSessionReports(t.Context(), keyed(&webv1.ConfigureSessionReportsRequest{Enabled: true})); err != nil {
		t.Fatal(err)
	}
	lead, leadStart, _ := f.createLead(t, goal)
	started := f.succeeded(t, leadStart, "started")
	builder := partThreeAText(started, "worker_id")
	builderStart, _ := f.startAgentOf(t, builder)
	f.released(t, lead, leadStart)

	// The builder works on while its lead has no process. Its question names the lead's first start.
	f.writeArguments(t, builderStart, "question", partThreeAQuestion(t, started, lead, question))
	f.release(t, builderStart, "ask")
	posted := partThreeAText(f.succeeded(t, builderStart, "asked"), "post_id")
	leadAgain := f.woken(t, lead, leadStart)
	f.prompted(t, leadAgain, question)
	f.released(t, builder, builderStart)
	before := f.where(t, builderStart)
	unsaved := filepath.Join(before, "unsaved.txt")
	if err := os.WriteFile(unsaved, []byte("kept"), 0o600); err != nil {
		t.Fatalf("The folder of the idle builder is gone: %v", err)
	}

	f.writeArguments(t, leadAgain, "reply", map[string]any{"to_agent_ids": []string{builder}, "kind": "answer", "text": answer, "reply_to_post_id": posted})
	f.succeeded(t, leadAgain, "replied")
	builderAgain := f.woken(t, builder, builderStart)
	f.prompted(t, builderAgain, answer)
	if after := f.where(t, builderAgain); after != before {
		t.Fatalf("The builder went on in %s, not in its own folder %s.", after, before)
	}
	if text, err := os.ReadFile(unsaved); err != nil || string(text) != "kept" {
		t.Fatalf("The builder's folder lost its work: %v", err)
	}
	f.released(t, builder, builderAgain)
	f.neverEnded(t, builder)
	if !dirty {
		if err := os.Remove(unsaved); err != nil {
			t.Fatal(err)
		}
	}

	// The stop asks for the report, so the builder has its process once more.
	f.writeArguments(t, leadAgain, "stop-arguments", map[string]any{"worker_id": builder})
	f.release(t, leadAgain, "stop")
	if record := f.record(t, leadAgain, "stopped"); !record.succeeded() || !strings.Contains(record.text(), "closing") {
		t.Fatalf("stop_worker did not say that the builder files its report first: %s", record.text())
	}
	last := f.woken(t, builder, builderAgain)
	if record := f.record(t, last, "report"); !record.succeeded() {
		t.Fatalf("The report was refused: %s", record.text())
	}
	f.log.wait(t, sprintSixWait, "the builder to stop", builder, func(a *webv1.Agent) bool { return a.GetState() == webv1.AgentState_AGENT_STATE_STOPPED })
	if dirty {
		if text, err := os.ReadFile(unsaved); err != nil || string(text) != "kept" {
			t.Fatalf("The final stop lost untracked work: %v", err)
		}
	} else if _, err := os.Stat(before); !os.IsNotExist(err) {
		t.Fatalf("The clean worktree remained after the final stop: %v", err)
	}
	if n := scalar[int](t, f.db, "SELECT count(*) FROM session_reports WHERE agent_id = $1 AND agent_submitted", builder); n != 1 {
		t.Fatalf("Studio saved %d reports, want one.", n)
	}
	f.neverEnded(t, lead)
}

// The owner stops a lead without a process, and resumes it as any stopped agent.
func TestIdleLeadIsStoppedByTheOwner(t *testing.T) {
	t.Parallel()
	f := newIdleFixture(t, nil)
	lead, start, _ := f.createLead(t, "Wait for a stop.")
	f.idle(t, lead)
	f.released(t, lead, start)
	f.stopAgent(t, lead)
	f.log.wait(t, sprintSixWait, "the idle lead to stop", lead, lifecycleStopped)
	if id, _ := f.startAgentOf(t, lead); id != start {
		t.Fatal("The stop started the lead again.")
	}
	text := "Go on."
	if _, err := f.resume(t, lead, &text); err != nil {
		t.Fatalf("The resume was refused (%s): %v", connect.CodeOf(err), err)
	}
	waitFor(t, sprintSixWait, "the resumed start", func() bool {
		id, _ := f.startAgentOf(t, lead)
		return id != start
	})
	f.idle(t, lead)
}

// The saved session of an idle lead is gone. The lead is errored with the cause, and the owner's message
// reaches its next start.
func TestIdleLeadWhoseSessionIsGone(t *testing.T) {
	t.Parallel()
	const message = "Are you there?"
	f := newIdleFixture(t, func(config *sprintSevenConfig, _ *linkv1.StartAgent, before int) {
		if before == 1 {
			config.Sessions = nil
		}
	})
	lead, start, _ := f.createLead(t, "Wait without your session.")
	f.idle(t, lead)
	f.released(t, lead, start)
	if _, err := f.message(t, lead, message); err != nil {
		t.Fatal(err)
	}
	second := f.woken(t, lead, start)
	f.log.wait(t, sprintSixWait, "the lead to be errored", lead, func(a *webv1.Agent) bool {
		return a.GetState() == webv1.AgentState_AGENT_STATE_FAILED && !a.GetHoldsFolder()
	})
	if _, err := f.resume(t, lead, nil); err != nil {
		t.Fatalf("The resume was refused (%s): %v", connect.CodeOf(err), err)
	}
	waitFor(t, sprintSixWait, "the start after the error", func() bool {
		id, _ := f.startAgentOf(t, lead)
		return id != second
	})
	f.waitThread(t, lead, "the answer to the message that waited", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(items, func(i *webv1.ThreadItem) bool {
			return i.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT && strings.Contains(i.GetText(), message)
		})
	})
}

// A helper without a process still has its place in the run. When the run ends, it goes on once more for its
// closing report, and then it stops and gives its folder back.
func TestIdleHelperKeepsItsPlaceInTheRun(t *testing.T) {
	t.Parallel()
	idle := newIdleFixture(t, func(config *sprintSevenConfig, start *linkv1.StartAgent, before int) {
		switch {
		case strings.Contains(start.GetGoal(), "Your step is Do."):
			config.Turns = [][]sprintSevenAction{{helperStart("one", "Task one"), sevenWait("more"), helperStart("two", "Task two"),
				sevenWait("result"), returnResult("result", "Done."), sevenText("Finished")}}
		case before == 0:
			config.Turns = [][]sprintSevenAction{{sevenText("Task one is done")}}
		default:
			config.Turns = [][]sprintSevenAction{reportTurn(map[string]any{"no_lesson": "Routine work."})}
		}
	})
	f := &workflowsFixture{partThreeBFixture: &partThreeBFixture{partThreeAFixture: idle.partThreeAFixture},
		flows: lgtmv1connect.NewWorkflowServiceClient(copyProjectHTTPClient(idle.server.HTTPClient), idle.server.URL)}
	f.recordSessions(t)
	f.saveProfile(t, 0, starterProfile("starter", "Start your helpers."))
	f.saveProfile(t, 0, reportingProfile("reports", "Do your task."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "pair", Name: "Pair", AgentLimit: 2, Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{
		ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} }), ownPlace("helper", "reports", nil),
	}})
	project := f.create(t, "pair", "A pair of agents", true)
	leadStart, _ := f.startAgentOf(t, project.GetLeadAgentId())
	helper := partThreeAText(f.succeeded(t, leadStart, "one"), "worker_id")
	helperStart, _ := f.startAgentOf(t, helper)
	idle.released(t, helper, helperStart)
	f.release(t, leadStart, "more")
	if reply := f.succeeded(t, leadStart, "two"); partThreeAText(reply, "waits_because") != "The run has 2 agents, which is its limit." {
		t.Fatalf("The start beside the idle helper answered %v, want one that waits for a place in the run.", reply)
	}
	if run := f.runOf(t, project.GetProjectId()); run.GetAgentsNow() != 2 {
		t.Fatalf("The run shows %d agents, want the idle helper among its two.", run.GetAgentsNow())
	}
	idle.neverEnded(t, helper)

	f.release(t, leadStart, "result")
	f.waitRun(t, project.GetProjectId(), "the end of the run", func(run *webv1.WorkflowRun) bool { return run.GetState() == runFinished })
	last := idle.woken(t, helper, helperStart)
	if record := f.record(t, last, "report"); !record.succeeded() {
		t.Fatalf("The report was refused: %s", record.text())
	}
	f.waitAgent(t, helper, webv1.AgentState_AGENT_STATE_STOPPED)
	f.waitFoldersBack(t)
}

// An idle lead without a process changes to the interactive mode on the same session.
func TestIdleLeadChangesItsRunMode(t *testing.T) {
	t.Parallel()
	f := newAccountUsageFixture(t)
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		return runModeResumable(f.config(id), start)
	}
	lead, start, _ := f.createLead(t, "Wait for another run mode.")
	defer runModeExplain(t, f, lead)()
	f.idle(t, lead)
	// This server has the quiet time of the product, so the lead becomes older.
	execute(t, f.db, "UPDATE agents SET idle_since = idle_since - interval '1 hour', created_at = created_at - interval '1 hour', started_at = started_at - interval '1 hour', last_output_at = last_output_at - interval '1 hour' WHERE id = $1", lead)
	execute(t, f.db, "UPDATE thread_items SET began_at = began_at - interval '1 hour', turn_opened_at = turn_opened_at - interval '1 hour' WHERE agent_id = $1", lead)
	(&idleFixture{&partThreeAFixture{sprintSevenFixture: f.sprintSevenFixture}}).released(t, lead, start)
	runModeChange(t, f.agents, lead, webv1.RunMode_RUN_MODE_INTERACTIVE)
	f.log.wait(t, runModeChangeWait, "the lead in the interactive mode", lead, func(agent *webv1.Agent) bool {
		return agent.GetRunMode() == webv1.RunMode_RUN_MODE_INTERACTIVE && agent.GetRunModeChange() == webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_NONE
	})
	if _, native := f.startAgentOf(t, lead); native.GetResumeSessionId() == "" || native.GetGoal() != "" {
		t.Fatalf("The change opened another session: %v.", native)
	}
	if scalar[bool](t, f.db, "SELECT idle_release IS NOT NULL FROM agents WHERE id = $1", lead) {
		t.Fatal("The interactive lead still counts as one without a process.")
	}
}

// An agent whose harness opens no saved session keeps its process, and so does an agent with an open turn.
func TestIdleAgentKeepsItsProcess(t *testing.T) {
	t.Parallel()
	f := newIdleFixture(t, func(config *sprintSevenConfig, start *linkv1.StartAgent, _ int) {
		config.Resume, config.Load = false, false
		if openingGoal(start) == "Work on." {
			config.Resume = true
			config.Turns = [][]sprintSevenAction{{sevenMark("working"), sevenWait("end")}}
		}
	})
	idle, idleStart, _ := f.createLead(t, "Wait without a saved session.")
	f.idle(t, idle)
	working, workingStart, _ := f.createLead(t, "Work on.")
	f.waitMarker(t, workingStart, "working")
	time.Sleep(3 * idleAfter)
	for agent, start := range map[string]string{idle: idleStart, working: workingStart} {
		record, ok := readLifecycleGuardRecord(f.opts.StateDir, start)
		if !ok || !sprintFiveGroupAlive(record.GroupID) || scalar[bool](t, f.db, "SELECT idle_release IS NOT NULL FROM agents WHERE id = $1", agent) {
			t.Fatal("An agent that needs its process gave it back.")
		}
	}
	if _, err := f.message(t, idle, "Still there?"); err != nil {
		t.Fatal(err)
	}
	f.waitPrompt(t, idleStart, "the message in the running process", "Still there?")
	f.release(t, workingStart, "end")
}

// where returns the folder that the stand-in of a start saw.
func (f *idleFixture) where(t *testing.T, startID string) string {
	t.Helper()
	f.waitMarker(t, startID, "where")
	return readSprintSevenFile[struct {
		Folder string `json:"folder"`
	}](t, f.marker(startID, "where")).Folder
}
