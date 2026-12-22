package linktest

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The checks LA1 and LA2 of sprint A, and the owner's part of LA5 without the browser: a lead
// plans on the board, workers take its tasks, and the owner moves, orders and adds to the work.
//
// The case starts a server, a client, a lead and two workers, so it takes longer than 20 seconds
// on a loaded host; it waits for no limit of the product.
func TestPartThreeABoard(t *testing.T) {
	t.Parallel()
	f := newPartThreeAFixture(t)
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			// The lead plans two sprints and four tasks of the first, tries a worker's tool, and
			// starts a builder on task 1.1 and a second builder without a task.
			config.Turns = [][]sprintSevenAction{{
				partThreeAList("lead-tools"),
				sevenWait(partThreeAAgreed),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Parser", "goal": "Parse the language.", "priority": "high"}}),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan-2", Arguments: map[string]any{
					"name": "Printer", "goal": "Print the language."}}),
				sevenCall(sprintSevenCall{Tool: "add_tasks", Result: "added", ArgumentsFile: "tasks"}),
				sevenCall(sprintSevenCall{Tool: "claim_task", Result: "lead-claim", Arguments: map[string]any{}}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started-a", ArgumentsFile: "start-a"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started-b", Arguments: sprintSevenStartArguments(
					"builder", "Take the next ready task of the board.", nil)}),
				sevenText("the lead planned and started two builders"),
			}}
		case 1:
			// The first builder holds task 1.1 and lists its tools.
			config.Turns = [][]sprintSevenAction{{partThreeAList("worker-tools"), sevenText("the first builder holds its task")}}
		case 2:
			// The second builder tries a task whose file is held and a task whose dependency is
			// open, and then takes the next ready task.
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "claim_task", Result: "files-held", ArgumentsFile: "claim-held"}),
				sevenCall(sprintSevenCall{Tool: "claim_task", Result: "not-ready", ArgumentsFile: "claim-open"}),
				sevenCall(sprintSevenCall{Tool: "claim_task", Result: "claimed", Arguments: map[string]any{}}),
				sevenText("the second builder took a task"),
			}}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, "part three board goal")

	// LA1. The lead's tool server lists the tools of a lead, and planning is open once the owner
	// agreed the end result.
	if tools := f.listed(t, leadStart, "lead-tools"); !partThreeAHasAll(tools, partThreeALeadTools) ||
		slices.Contains(tools, "claim_task") || slices.Contains(tools, "finish_task") {
		t.Fatalf("The lead's tool server lists %v, want the fifteen tools of a lead and no tool of a worker only.", tools)
	}
	f.agree(t, project, leadStart)
	plan := f.succeeded(t, leadStart, "plan")
	second := f.succeeded(t, leadStart, "plan-2")
	sprintID := partThreeAText(plan, "sprint_id")
	if sprintID == "" || partThreeAText(plan, "label") != "1" || partThreeAText(plan, "phase_id") != "plan" ||
		partThreeAText(second, "label") != "2" {
		t.Fatalf("plan_sprint returned %v and %v, want sprints 1 and 2 in the phase plan.", plan, second)
	}
	f.writeArguments(t, leadStart, "tasks", map[string]any{"sprint_id": sprintID, "tasks": []any{
		partThreeATask("Lexer", "build", []string{"lexer.go"}),
		partThreeATask("Parser", "build", []string{"parser.go"}, "#1"),
		partThreeATask("Tokens", "build", []string{"lexer.go", "tokens.go"}),
		partThreeATask("Printer", "build", []string{"printer.go"}),
	}})
	ids := partThreeATaskIDs(t, f.succeeded(t, leadStart, "added"))
	for _, label := range []string{"1.1", "1.2", "1.3", "1.4"} {
		if ids[label] == "" {
			t.Fatalf("add_tasks returned the labels %v, want 1.1 to 1.4.", ids)
		}
	}
	f.writeArguments(t, leadStart, "start-a", partThreeAStartOnTask(ids["1.1"]))

	sprints := f.sprints(t, project)
	first := slices.IndexFunc(sprints, func(sprint *webv1.Sprint) bool { return sprint.GetId() == sprintID })
	if first < 0 || sprints[first].GetPhaseId() != "plan" || sprints[first].GetLane() != webv1.SprintLane_SPRINT_LANE_PLANNED ||
		sprints[first].GetPriority() != webv1.SprintPriority_SPRINT_PRIORITY_HIGH || len(sprints) != 2 {
		t.Fatal("WatchSprints did not show sprint 1 in 3 Plan, in the lane planned, with its priority, beside sprint 2.")
	}
	tasks := f.tasks(t, project)
	parser := partThreeALabel(tasks, "1.2")
	if len(tasks) != 4 || parser == nil || !slices.Equal(parser.GetDependsOnTaskIds(), []string{ids["1.1"]}) {
		t.Fatal("WatchTasks did not show the four tasks with labels 1.1 to 1.4, and 1.2 depending on 1.1.")
	}
	workflowReply, err := f.work.GetWorkflow(t.Context(), connect.NewRequest(&webv1.GetWorkflowRequest{ProjectId: project}))
	if err != nil || workflowReply.Msg.GetSource() != webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED {
		t.Fatalf("GetWorkflow did not name the shipped build loop as the project's workflow (%s).", connect.CodeOf(err))
	}

	// LA2. A lead's claim_task is refused, because a lead does not have the tool. The client refuses
	// a tool outside the start's set before the call leaves the machine (2026-12-19). The server's
	// own refusal, "not a worker", is a check of its board and teams packages.
	claim := f.called(t, leadStart, "lead-claim")
	if !claim.refused() || !strings.Contains(claim.text(), "This tool is not available to this agent.") {
		t.Fatalf("The lead's claim_task returned %s, want the refusal of a tool that a lead does not have.", claim.Result)
	}
	if slices.ContainsFunc(f.relay.sideCalls(), func(call sprintSevenSideCall) bool {
		request, ok := call.request.(*linkv1.CallToolRequest)
		return ok && request.GetAgentId() == lead && request.GetClaimTask() != nil
	}) {
		t.Fatal("The lead's claim_task reached the server, want the client to refuse it.")
	}

	// LA2. start_worker with task 1.1 starts a builder that holds it, and whose first message is the
	// task's brief. The claim records the worker's harness, model and effort.
	started := f.succeeded(t, leadStart, "started-a")
	builder := partThreeAText(started, "worker_id")
	if builder == "" || partThreeAText(started, "task_label") != "1.1" {
		t.Fatalf("start_worker with task 1.1 returned %v, want the worker and the label 1.1.", started)
	}
	builderStart, start := f.startAgentOf(t, builder)
	if start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER {
		t.Fatalf("The builder's start offered the tool set %s, want the set of a worker.", start.GetToolSet())
	}
	if tools := f.listed(t, builderStart, "worker-tools"); !partThreeASameSet(tools, partThreeAWorkerTools) {
		t.Fatalf("The builder's tool server lists %v, want %v.", tools, partThreeAWorkerTools)
	}
	f.waitPrompt(t, builderStart, "the builder's first message with its task", "Your task is 1.1: Lexer", "lexer.go", ids["1.1"])
	lexer := f.task(t, project, "1.1", "task 1.1 held by the builder", func(task *webv1.Task) bool {
		return task.GetState() == webv1.TaskState_TASK_STATE_CLAIMED && task.GetHolderAgentId() == builder
	})
	if start.GetModelId() == "" || start.GetEffortId() == "" || !slices.ContainsFunc(lexer.GetHistory(), func(event *webv1.TaskEvent) bool {
		return (event.GetKind() == webv1.TaskEventKind_TASK_EVENT_KIND_ASSIGNED || event.GetKind() == webv1.TaskEventKind_TASK_EVENT_KIND_CLAIMED) &&
			event.GetAgentId() == builder && event.GetHarness() == "claude" && event.GetModelId() == start.GetModelId() &&
			event.GetEffortId() == start.GetEffortId()
	}) {
		t.Fatalf("The history of task 1.1 does not name the builder's harness, model and effort: %v", lexer.GetHistory())
	}

	// LA2. The second builder's claim_task takes the ready task 1.4: task 1.2 waits for 1.1, and
	// task 1.3 names lexer.go, a file of the claimed task 1.1.
	second2 := partThreeAText(f.succeeded(t, leadStart, "started-b"), "worker_id")
	secondStart := f.start(t, 2)
	if id, _ := f.startAgentOf(t, second2); id != secondStart {
		t.Fatal("The second builder's start was not the third start, so the plan of the starts does not hold.")
	}
	f.writeArguments(t, secondStart, "claim-held", map[string]any{"task_id": ids["1.3"]})
	f.writeArguments(t, secondStart, "claim-open", map[string]any{"task_id": ids["1.2"]})
	if kind := f.refused(t, secondStart, second2, "files-held", func(request *linkv1.CallToolRequest) bool {
		return request.GetClaimTask().GetTaskId() == ids["1.3"]
	}); kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_FILES_HELD {
		t.Fatalf("The claim of task 1.3, whose file a claimed task names, was refused as %s, want task files held.", kind)
	}
	if kind := f.refused(t, secondStart, second2, "not-ready", func(request *linkv1.CallToolRequest) bool {
		return request.GetClaimTask().GetTaskId() == ids["1.2"]
	}); kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_NOT_READY {
		t.Fatalf("The claim of task 1.2, whose dependency is open, was refused as %s, want task not ready.", kind)
	}
	claimed := f.succeeded(t, secondStart, "claimed")
	if label := partThreeAText(claimed, "task", "task", "label"); label != "1.4" {
		t.Fatalf("The second builder's claim_task took task %q, want the ready task 1.4.", label)
	}
	f.task(t, project, "1.4", "task 1.4 held by the second builder", func(task *webv1.Task) bool {
		return task.GetState() == webv1.TaskState_TASK_STATE_CLAIMED && task.GetHolderAgentId() == second2
	})

	// LA5 without the browser. The owner orders the two cards of the lane planned, moves sprint 1
	// to 4 Build, and adds a task to it. The lead hears of the move and of the task.
	secondID := partThreeAText(second, "sprint_id")
	rank := connect.NewRequest(&webv1.RankSprintRequest{SprintId: secondID, BeforeSprintId: &sprintID})
	rank.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.work.RankSprint(t.Context(), rank); err != nil {
		t.Fatalf("The owner could not order sprint 2 before sprint 1 (%s).", connect.CodeOf(err))
	}
	sprints = f.sprints(t, project)
	slices.SortFunc(sprints, func(a, b *webv1.Sprint) int { return int(a.GetRank() - b.GetRank()) })
	if len(sprints) != 2 || sprints[0].GetId() != secondID {
		t.Fatal("WatchSprints did not show sprint 2 before sprint 1 after the owner ordered the lane.")
	}
	move := connect.NewRequest(&webv1.MoveSprintRequest{SprintId: sprintID, ToPhaseId: "build"})
	move.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.work.MoveSprint(t.Context(), move); err != nil {
		t.Fatalf("The owner could not move sprint 1 to 4 Build (%s).", connect.CodeOf(err))
	}
	f.noticeWith(t, lead, lead, "the lead's message about the owner's move", "The owner moved sprint 1", "4 Build")
	add := connect.NewRequest(&webv1.AddTaskRequest{SprintId: sprintID, Task: &webv1.TaskSpec{
		Title: "Errors", Brief: "Report the parser's errors.", Kind: webv1.TaskKind_TASK_KIND_BUILD, Files: []string{"errors.go"},
		WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, ComplexityReason: "Report errors in one file.",
		Complexity: webv1.WorkerComplexity_WORKER_COMPLEXITY_LOW}})
	add.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.work.AddTask(t.Context(), add); err != nil {
		t.Fatalf("The owner could not add a task to sprint 1 (%s).", connect.CodeOf(err))
	}
	f.noticeWith(t, lead, lead, "the lead's message about the owner's task", "The owner added task 1.5, Errors")
	moved := slices.IndexFunc(f.sprints(t, project), func(sprint *webv1.Sprint) bool {
		return sprint.GetId() == sprintID && sprint.GetPhaseId() == "build" && sprint.GetLane() == webv1.SprintLane_SPRINT_LANE_IN_PROGRESS
	})
	added := partThreeALabel(f.tasks(t, project), "1.5")
	if moved < 0 || added == nil || !added.GetAddedByOwner() || !strings.Contains(added.GetBrief(), "parser's errors") {
		t.Fatal("WatchSprints and WatchTasks did not show sprint 1 in 4 Build and the owner's task 1.5.")
	}
}

// partThreeAHasAll reports whether names holds every wanted name.
func partThreeAHasAll(names, want []string) bool {
	for _, name := range want {
		if !slices.Contains(names, name) {
			return false
		}
	}
	return true
}

// partThreeASameSet reports whether names holds exactly the wanted names, in any order.
func partThreeASameSet(names, want []string) bool {
	return len(names) == len(want) && partThreeAHasAll(names, want)
}
