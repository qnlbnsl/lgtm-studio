package linktest

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The checks T1, T2 and T5 of sprint 7: a lead starts a worker with LGTM Studio's tools, a worker
// with a branch works in its own worktree, and the server enforces the tools' rules.
//
// Each case starts a server, a client and the stand-in, and waits for no limit of the product.
func TestSprintSevenTools(t *testing.T) {
	t.Parallel()
	t.Run("StartWorker", parallel(testSprintSevenStartWorker))
	t.Run("WorktreeBranch", parallel(testSprintSevenWorktreeBranch))
	t.Run("OtherLead", parallel(testSprintSevenOtherLead))
	t.Run("Receipts", parallel(testSprintSevenReceipts))
}

// started waits for the lead's call of start_worker and requires that it succeeded.
func (f *sprintSevenFixture) started(t *testing.T, startID, name string) sprintSevenRecord {
	t.Helper()
	record := f.record(t, startID, name)
	requireSprintSevenGiven(t, record)
	if !record.succeeded() {
		t.Fatalf("The lead's call of start_worker did not succeed: %s %s", record.Result, record.Error)
	}
	return record
}

// workerWithTask waits for the worker of a lead that has the task.
func (f *sprintSevenFixture) workerWithTask(t *testing.T, lead, task string) *webv1.Agent {
	t.Helper()
	var worker *webv1.Agent
	waitFor(t, sprintSixWait, "the worker with its task in the watch of agents", func() bool {
		workers := f.agentsWhere(func(agent *webv1.Agent) bool {
			return agent.GetStartedByAgentId() == lead && agent.GetTask() == task
		})
		if len(workers) > 0 {
			worker = workers[0]
		}
		return worker != nil
	})
	return worker
}

// snapshot reads one fresh snapshot of every agent from the server.
func (f *sprintSevenFixture) snapshot(t *testing.T) []*webv1.Agent {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	watch, err := f.sprintSixFixture.agents.WatchAgents(ctx, connect.NewRequest(&webv1.WatchAgentsRequest{}))
	if err != nil {
		t.Fatalf("The watch of agents could not be opened (%s).", connect.CodeOf(err))
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatal("The watch of agents sent no snapshot.")
	}
	return watch.Msg().GetAll().GetAgents()
}

func (f *sprintSevenFixture) workingWorker(t *testing.T, worker string) *webv1.Agent {
	t.Helper()
	return f.log.wait(t, sprintSixWait, "the worker to work", worker, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_WORKING
	})
}

// T1. A stand-in lead calls start_worker through the real tool process, and asks for its own
// checkout as sprint 9 allows. The builder starts there with the task as its first message,
// the builder's instructions and the requested permission level. The server selects the model
// and effort for a medium backend task. The runner allows the tool call, and the worker appears
// in WatchAgents with its role and lead.
func testSprintSevenStartWorker(t *testing.T) {
	const goal = "sprint seven lead goal"
	f := newSprintSevenFixture(t, lifecycleOptions{})
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if n == 0 {
			// The lead asks permission for each tool, as Claude Code does in its plan mode.
			config.AskTools = true
			config.Turns = [][]sprintSevenAction{{
				// From sprint 9 a worker without a branch gets a worktree, so the lead asks for its checkout.
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", sprintSevenTask,
					map[string]any{"permission_level": "automatic_review", "in_lead_checkout": true})}),
				sevenText("the lead started a builder"),
			}}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, goal)
	record := f.started(t, leadStart, "started")
	if !record.Asked || record.Permission != "allow" {
		t.Fatalf("The runner answered the lead's permission request for start_worker with %q, want allow once.", record.Permission)
	}

	worker := f.worker(t, lead)
	if worker.GetRole() != webv1.AgentRole_AGENT_ROLE_BUILDER || worker.GetTask() != sprintSevenTask ||
		worker.GetProjectId() != project || worker.GetClientId() != f.id || worker.GetHarness() != "claude" ||
		worker.Branch != nil || worker.WorktreePath != nil {
		t.Fatal("The worker did not appear as a builder of the lead's project, on the lead's machine, with its task and no branch.")
	}
	workerStart, start := f.startAgentOf(t, worker.GetId())
	_, leadAgentStart := f.startAgentOf(t, lead)
	// From stage 1, part 3, sprint A, a worker has the tools of a worker.
	if leadAgentStart.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD || start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER {
		t.Fatal("The lead's start did not offer the tools of a lead, or the worker's start did not offer the tools of a worker.")
	}
	if start.GetSharedClaimAgentId() != lead || start.WorktreeBranch != nil {
		t.Fatal("The worker's start did not share the claim of its lead's folder.")
	}
	if start.GetPermissionLevel() != linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW ||
		start.GetModelId() != settingsSonnet || start.GetEffortId() != "high" || start.GetGoal() != sprintSevenTask {
		t.Fatal("The worker's start did not carry the chosen level, model, effort and task.")
	}
	if len(start.GetInstructionsSha256()) != 32 || len(leadAgentStart.GetInstructionsSha256()) != 32 ||
		bytes.Equal(start.GetInstructionsSha256(), leadAgentStart.GetInstructionsSha256()) {
		t.Fatal("The worker's start and the lead's start did not carry instructions of their own roles.")
	}
	f.log.wait(t, sprintSixWait, "the worker to answer its task", worker.GetId(), sprintFiveIdle)

	journal := f.journal(t, workerStart)
	opening := sprintSevenOpening(t, journal)
	// Since stage 1, part 5, the lead of a work project works in a worktree, and a worker in its
	// lead's checkout opens the lead's worktree ("The workers of a lead that works in a worktree" in
	// docs/specs/2026-12-01-repositories-in-full-design.md).
	leadFolder := f.log.latest(lead).GetWorktreePath()
	if leadFolder == "" || sprintSevenRealPath(t, opening.params(t).CWD) != sprintSevenRealPath(t, leadFolder) {
		t.Fatal("The worker did not start in its lead's folder.")
	}
	if !slices.Contains(sprintSevenServers(t, opening), "lgtm") {
		t.Fatal("The worker's session was not given the MCP server lgtm with the tools of a worker.")
	}
	if sprintSevenInstructions(t, opening, start.GetInstructionsSha256()) == "" {
		t.Fatal("The builder's instructions did not reach the worker's session through its options.")
	}
	prompts := sprintSixCalls(journal, "session/prompt")
	if len(prompts) == 0 || !strings.Contains(prompts[0].text(t), sprintSevenTask) {
		t.Fatal("The worker's first message was not its task.")
	}
	choices := sprintSevenChoices(t, journal)
	values := make([]string, 0, len(choices))
	for _, value := range choices {
		values = append(values, value)
	}
	for _, want := range []string{"auto", settingsSonnet, "high"} {
		if !slices.Contains(values, want) {
			t.Fatalf("The worker's session was not set to %s; it was set to %v.", want, choices)
		}
	}
	if f.log.latest(lead).GetState() == webv1.AgentState_AGENT_STATE_FAILED {
		t.Fatal("The lead failed after it started a worker.")
	}
}

// T2. start_worker with a new branch starts the worker in a worktree on that branch, made from the
// lead's commit. AgentStarted reports the path. A second worker with the same branch is refused
// while the first lives.
func testSprintSevenWorktreeBranch(t *testing.T) {
	const goal = "sprint seven worktree goal"
	f := newSprintSevenFixture(t, lifecycleOptions{})
	head := sprintSevenGit(t, f.checkout, "rev-parse", "HEAD")
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{
				{sevenCall(sprintSevenCall{Tool: "start_worker", Result: "first",
					Arguments: sprintSevenStartArguments("builder", sprintSevenTask, map[string]any{"branch": sprintSevenBranch})}),
					sevenText("the lead started a builder on a branch")},
				{sevenCall(sprintSevenCall{Tool: "start_worker", Result: "second", ArgumentsFile: "second-arguments"}),
					sevenText("the lead tried a second worker")},
			}
		case 1:
			// The worker keeps working, so that it lives while the second call is made.
			config.Turns = [][]sprintSevenAction{{{Where: "where.json"}, sevenText("the worker sees its folder"), {Stall: true}}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	f.started(t, leadStart, "first")
	worker := f.worker(t, lead)
	workerStart, start := f.startAgentOf(t, worker.GetId())
	if start.GetWorktreeBranch() != sprintSevenBranch || start.SharedClaimAgentId != nil {
		t.Fatal("The worker's start did not carry its branch, or shared its lead's claim.")
	}
	seen := f.where(t, workerStart, "where.json")
	stored := f.log.wait(t, sprintSixWait, "the worker's worktree on its record", worker.GetId(), func(agent *webv1.Agent) bool {
		return agent.GetWorktreePath() != "" && agent.GetState() == webv1.AgentState_AGENT_STATE_WORKING
	})
	if stored.GetBranch() != sprintSevenBranch {
		t.Fatal("The worker's record did not hold its branch.")
	}
	if seen.Error != "" || sprintSevenRealPath(t, seen.Folder) != sprintSevenRealPath(t, stored.GetWorktreePath()) {
		t.Fatal("The worker did not run in the worktree that its start reported.")
	}
	if sprintSevenRealPath(t, seen.Folder) == sprintSevenRealPath(t, f.checkout) {
		t.Fatal("The worker with a branch ran in its lead's folder.")
	}
	if seen.Branch != sprintSevenBranch || seen.Head != head {
		t.Fatalf("The worktree held %q at %s, want the new branch at the lead's commit.", seen.Branch, seen.Head)
	}
	if sprintSevenRealPath(t, seen.CommonDir) != sprintSevenRealPath(t, f.checkout+"/.git") {
		t.Fatal("The worktree does not belong to the lead's repository.")
	}

	f.idle(t, lead)
	f.writeArguments(t, leadStart, "second-arguments",
		sprintSevenStartArguments("builder", "a second task on the same branch", map[string]any{"branch": sprintSevenBranch}))
	if _, err := f.message(t, lead, "start a second worker on the same branch"); err != nil {
		t.Fatalf("The owner's message to the idle lead was refused (%s).", connect.CodeOf(err))
	}
	second := f.record(t, leadStart, "second")
	requireSprintSevenGiven(t, second)
	if !second.refused() {
		t.Fatal("A second worker on a branch that a living worker's worktree holds was not refused.")
	}
	f.idle(t, lead)
	if workers := slices.DeleteFunc(f.snapshot(t), func(agent *webv1.Agent) bool {
		return agent.GetStartedByAgentId() != lead
	}); len(workers) != 1 {
		t.Fatalf("The lead has %d workers, want the first one only.", len(workers))
	}
}

// T5, first part. A lead cannot act on another lead's worker, and a level above the lead's is
// refused.
func testSprintSevenOtherLead(t *testing.T) {
	f := newSprintSevenFixture(t, lifecycleOptions{})
	second, _, _ := gitCheckout(t)
	repository := requireAddReply(t, addFolder(t.Context(), f.projects, f.id, newPairedID(), second), f.id, second).GetRepository().GetId()
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", sprintSevenTask, nil)}),
				sevenText("the first lead started a builder"),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{sevenText("the first lead's worker begins"), {Stall: true}}}
		case 2:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "read_worker", ArgumentsFile: "worker", Result: "read"}),
				sevenCall(sprintSevenCall{Tool: "stop_worker", ArgumentsFile: "worker", Result: "stop"}),
				sevenCall(sprintSevenCall{Tool: "post", ArgumentsFile: "message", Result: "messaged"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "above", Arguments: sprintSevenStartArguments("builder", "a task above the lead's level",
					map[string]any{"permission_level": "automatic_review"})}),
				sevenText("the second lead is done"),
			}}
		}
		return config
	}
	first, firstStart, _ := f.createLead(t, "sprint seven first lead")
	f.started(t, firstStart, "started")
	worker := f.worker(t, first)
	f.workingWorker(t, worker.GetId())
	if id, _ := f.startAgentOf(t, worker.GetId()); id != f.start(t, 1) {
		t.Fatal("The worker's start was not the second start, so the plan of the starts does not hold.")
	}

	readOnly := webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	other := f.createLeadOn(t, repository, "sprint seven second lead", &readOnly)
	otherStart := f.start(t, 2)
	if id, _ := f.startAgentOf(t, other); id != otherStart {
		t.Fatal("The second lead's start was not the third start, so the plan of the starts does not hold.")
	}
	f.writeArguments(t, otherStart, "worker", map[string]any{"worker_id": worker.GetId()})
	f.writeArguments(t, otherStart, "message", map[string]any{"to_agent_ids": []string{worker.GetId()}, "kind": "request", "action_required": true, "text": "a request from another lead"})
	for _, name := range []string{"read", "stop", "messaged"} {
		record := f.record(t, otherStart, name)
		requireSprintSevenGiven(t, record)
		if !record.refused() {
			t.Fatalf("The call %s of another lead's worker was not refused.", name)
		}
	}
	above := f.record(t, otherStart, "above")
	requireSprintSevenGiven(t, above)
	if !above.refused() {
		t.Fatal("A worker with a level above its read-only lead's was not refused.")
	}
	f.idle(t, other)

	agents := f.snapshot(t)
	if slices.ContainsFunc(agents, func(agent *webv1.Agent) bool { return agent.GetStartedByAgentId() == other }) {
		t.Fatal("The read-only lead started a worker above its level.")
	}
	index := slices.IndexFunc(agents, func(agent *webv1.Agent) bool { return agent.GetId() == worker.GetId() })
	if index < 0 || agents[index].GetState() != webv1.AgentState_AGENT_STATE_WORKING || agents[index].GetStopping() {
		t.Fatal("Another lead's call changed the first lead's worker.")
	}
	if slices.ContainsFunc(f.thread(t, worker.GetId()), func(item *webv1.ThreadItem) bool {
		return item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT && item.GetOriginAgentId() == other
	}) {
		t.Fatal("Another lead's message reached the first lead's worker.")
	}
}

// T5, second part. A repeated call identifier returns the first reply, and only one worker exists.
// A call on a link that is not current, and a call with the secret of an ended start, are refused.
// A worker's session has the MCP server lgtm with the tools of a worker (stage 1, part 3, sprint A).
func testSprintSevenReceipts(t *testing.T) {
	f := newSprintSevenFixture(t, lifecycleOptions{})
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if n == 0 {
			// The lead keeps working, because a tool is called inside a turn.
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", sprintSevenTask, nil)}),
				sevenMark("called"), sevenWait("release"), sevenText("the lead was released"),
			}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, "sprint seven receipts goal")
	f.started(t, leadStart, "started")
	worker := f.worker(t, lead)
	f.waitMarker(t, leadStart, "called")

	calls := slices.DeleteFunc(f.relay.sideCalls(), func(call sprintSevenSideCall) bool {
		request, ok := call.request.(*linkv1.CallToolRequest)
		return call.method != "CallTool" || call.failed || !ok || request.GetStartWorker() == nil
	})
	if len(calls) != 1 {
		t.Fatalf("The relay forwarded %d answered calls of start_worker, want one.", len(calls))
	}
	first := calls[0]
	request := first.request.(*linkv1.CallToolRequest)
	link := f.server.Link()
	call := func(msg *linkv1.CallToolRequest, token string) (*linkv1.CallToolResponse, error) {
		req := connect.NewRequest(msg)
		req.Header().Set(sprintSevenTokenHeader, token)
		reply, err := link.CallTool(t.Context(), req)
		if err != nil {
			return nil, err
		}
		return reply.Msg, nil
	}
	repeated, err := call(proto.Clone(request).(*linkv1.CallToolRequest), first.token)
	if err != nil || !proto.Equal(repeated, first.reply) {
		t.Fatalf("A repeated call identifier did not return the first reply (%s).", sprintSevenErr(err))
	}
	changed := proto.Clone(request).(*linkv1.CallToolRequest)
	changed.GetStartWorker().Task = "another task under the same call identifier"
	if _, err := call(changed, first.token); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("The same call identifier with another request returned %s, want already_exists.", sprintSevenErr(err))
	}
	if workers := slices.DeleteFunc(f.snapshot(t), func(agent *webv1.Agent) bool {
		return agent.GetStartedByAgentId() != lead
	}); len(workers) != 1 {
		t.Fatalf("The lead has %d workers after the repeated call, want one.", len(workers))
	}

	f.cut(t)
	f.reopen(t)
	stale := &linkv1.CallToolRequest{AgentId: request.GetAgentId(), StartId: request.GetStartId(), RunId: request.GetRunId(),
		CallId: newPairedID(), Tool: &linkv1.CallToolRequest_ListWorkers{ListWorkers: &linkv1.ListWorkersRequest{}}}
	if _, err := call(stale, first.token); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("A call with the token of a replaced stream returned %s, want unauthenticated.", sprintSevenErr(err))
	}

	workerStart, start := f.startAgentOf(t, worker.GetId())
	f.log.wait(t, sprintSixWait, "the worker to answer its task", worker.GetId(), sprintFiveIdle)
	if start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER || !slices.Contains(sprintSevenServers(t, sprintSevenOpening(t, f.journal(t, workerStart))), "lgtm") {
		t.Fatal("The worker's session was not given the MCP server lgtm with the tools of a worker.")
	}

	f.release(t, leadStart, "release")
	f.stopAgent(t, lead)
	f.log.wait(t, sprintSixWait, "the lead to stop", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED
	})
	launch := readSprintSevenFile[sprintSevenLaunch](t, f.marker(leadStart, "mcp-lgtm.json"))
	result, failure, err := sprintSevenToolProcess(t, launch, "list_workers", map[string]any{})
	if err == nil && failure == nil && !sprintSevenIsError(result) {
		t.Fatal("A call with the secret of an ended start was answered.")
	}
}
