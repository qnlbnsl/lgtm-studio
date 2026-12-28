package linktest

import (
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The check LA3 of sprint A: a worker finishes its task, a handoff returns a task with its note,
// and a stopped holder's claim moves to another worker with assign_task.
//
// This sprint exercises task handoffs without test runs or review.
// The case starts a server, a runner, a lead and two
// workers, so it takes longer than 20 seconds on a loaded host; it waits for no limit of the
// product.
func TestPartThreeAFinish(t *testing.T) {
	t.Parallel()
	const handoffNote = "The parser's grammar is half written; the expressions remain."
	f := newPartThreeBFixture(t)
	commit := sprintSevenGit(t, f.checkout, "rev-parse", "HEAD")
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenWait(partThreeAAgreed),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Parser", "goal": "Parse the language."}}),
				sevenCall(sprintSevenCall{Tool: "add_tasks", Result: "added", ArgumentsFile: "tasks"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started-a", ArgumentsFile: "start-a"}),
				sevenWait("start-b"),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started-b", Arguments: sprintSevenStartArguments(
					"builder", "Take the next ready task of the board.", nil)}),
				sevenCall(sprintSevenCall{Tool: "assign_task", Result: "assigned", ArgumentsFile: "assign"}),
				sevenText("the lead gave the stopped builder's task to the second builder"),
			}}
		case 1:
			// The first builder finishes task 1.1 and takes task 1.2, which it still holds when its
			// turn ends. In its next turn it hands task 1.2 back and takes task 1.3.
			config.Turns = [][]sprintSevenAction{
				{sevenCall(sprintSevenCall{Tool: "finish_task", Result: "finished", ArgumentsFile: "finish"}),
					sevenCall(sprintSevenCall{Tool: "claim_task", Result: "claimed", Arguments: map[string]any{}}),
					sevenText("the first builder holds the parser")},
				{sevenCall(sprintSevenCall{Tool: "finish_task", Result: "handed", ArgumentsFile: "handoff"}),
					sevenCall(sprintSevenCall{Tool: "claim_task", Result: "claimed-printer", ArgumentsFile: "claim-printer"}),
					sevenText("the first builder holds the printer")},
			}
		case 2:
			// The second builder takes the handed-over task, reads its note, and finishes it.
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "claim_task", Result: "claimed", Arguments: map[string]any{}}),
				sevenCall(sprintSevenCall{Tool: "read_task", Result: "read", ArgumentsFile: "read-arguments"}),
				sevenCall(sprintSevenCall{Tool: "finish_task", Result: "finished", ArgumentsFile: "finish"}),
				sevenText("the second builder finished the parser"),
			}, {
				sevenCall(sprintSevenCall{Tool: "finish_task", Result: "unobserved", ArgumentsFile: "bad-commit"}),
				sevenText("The printer still needs work."),
			}}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, "part three finish goal")
	f.agree(t, project, leadStart)
	sprintID := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
	f.keepChangedCopy(t, sprintID, func(workflow map[string]any) {
		settings := workflow["settings"].(map[string]any)
		settings["tests"], settings["agent_review"] = false, false
	})
	f.writeArguments(t, leadStart, "tasks", map[string]any{"sprint_id": sprintID, "tasks": []any{
		partThreeATask("Lexer", "other", []string{"lexer.go"}),
		partThreeATask("Parser", "other", []string{"parser.go"}),
		partThreeATask("Printer", "build", []string{"printer.go"}),
	}})
	ids := partThreeATaskIDs(t, f.succeeded(t, leadStart, "added"))
	f.writeArguments(t, leadStart, "start-a", partThreeAStartOnTask(ids["1.1"]))
	builder := partThreeAText(f.succeeded(t, leadStart, "started-a"), "worker_id")
	builderStart := f.start(t, 1)
	if id, _ := f.startAgentOf(t, builder); id != builderStart {
		t.Fatal("The first builder's start was not the second start, so the plan of the starts does not hold.")
	}

	// Finishing one task without a review or a newly unlocked dependency is passive.
	f.writeArguments(t, builderStart, "finish", map[string]any{"task_id": ids["1.1"], "outcome": "complete",
		"summary": "The lexer reads every token.", "commit": commit, "files_changed": []string{"lexer.go"}})
	if state := partThreeAText(f.succeeded(t, builderStart, "finished"), "state"); state != "done" {
		t.Fatalf("finish_task as complete returned the state %q, want done.", state)
	}
	if label := partThreeAText(f.succeeded(t, builderStart, "claimed"), "task", "task", "label"); label != "1.2" {
		t.Fatalf("The builder's claim_task took task %q, want the oldest ready task 1.2.", label)
	}
	f.idle(t, builder)
	if len(sprintSevenNotices(f.thread(t, lead), builder)) != 0 {
		t.Fatal("The builder's completion issued an unsolicited message.")
	}
	lexer := partThreeALabel(f.tasks(t, project), "1.1")
	if lexer.GetState() != webv1.TaskState_TASK_STATE_DONE || lexer.GetOutcome() != webv1.TaskOutcome_TASK_OUTCOME_COMPLETE ||
		lexer.GetCommit() != commit || lexer.GetSummary() != "The lexer reads every token." ||
		!slices.Equal(lexer.GetFilesChanged(), []string{"lexer.go"}) {
		t.Fatal("WatchTasks did not show task 1.1 done, with its outcome, summary, commit and changed files.")
	}

	// A handoff returns task 1.2 to queued with its note. The builder then takes task 1.3, and the
	// owner stops it: its claim stays, and the task shows that its holder ended.
	f.writeArguments(t, builderStart, "handoff", map[string]any{"task_id": ids["1.2"], "outcome": "handoff", "summary": handoffNote})
	f.writeArguments(t, builderStart, "claim-printer", map[string]any{"task_id": ids["1.3"]})
	f.idle(t, builder)
	if _, err := f.message(t, builder, "hand the parser back and take the printer"); err != nil {
		t.Fatalf("The owner's message to the idle builder was refused (%v).", err)
	}
	if state := partThreeAText(f.succeeded(t, builderStart, "handed"), "state"); state != "queued" {
		t.Fatalf("finish_task as handoff returned the state %q, want queued.", state)
	}
	f.succeeded(t, builderStart, "claimed-printer")
	handoff := f.noticeWith(t, lead, builder, "the handoff to the lead", handoffNote)
	if handoff.GetPostId() == "" || scalar[int](t, f.db, "SELECT count(*) FROM posts WHERE id=$1 AND task_id=$2 AND action_required", handoff.GetPostId(), ids["1.2"]) != 1 {
		t.Fatal("The handoff did not use the parser's board post.")
	}
	parser := partThreeALabel(f.tasks(t, project), "1.2")
	if parser.GetState() != webv1.TaskState_TASK_STATE_QUEUED || parser.HolderAgentId != nil || parser.GetHandoffNote() != handoffNote {
		t.Fatal("WatchTasks did not show task 1.2 queued without a holder, with the handoff's note.")
	}
	f.idle(t, builder)
	f.stopAgent(t, builder)
	f.log.wait(t, sprintSixWait, "the first builder to stop", builder, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED
	})
	f.task(t, project, "1.3", "task 1.3 held by its stopped holder", func(task *webv1.Task) bool {
		return task.GetState() == webv1.TaskState_TASK_STATE_CLAIMED && task.GetHolderAgentId() == builder && task.GetHolderEnded()
	})

	// The second builder's claim_task takes the handed-over task 1.2 and not task 1.3, whose
	// holder ended. Its read_task shows the note.
	f.release(t, leadStart, "start-b")
	second := partThreeAText(f.succeeded(t, leadStart, "started-b"), "worker_id")
	secondStart := f.start(t, 2)
	if id, _ := f.startAgentOf(t, second); id != secondStart {
		t.Fatal("The second builder's start was not the third start, so the plan of the starts does not hold.")
	}
	f.writeArguments(t, secondStart, "read-arguments", map[string]any{"task_id": ids["1.2"]})
	f.writeArguments(t, secondStart, "finish", map[string]any{"task_id": ids["1.2"], "outcome": "complete",
		"summary": "The parser reads expressions."})
	if label := partThreeAText(f.succeeded(t, secondStart, "claimed"), "task", "task", "label"); label != "1.2" {
		t.Fatalf("The second builder's claim_task took task %q, want the handed-over task 1.2.", label)
	}
	if note := partThreeAText(f.succeeded(t, secondStart, "read"), "handoff_note"); note != handoffNote {
		t.Fatalf("read_task of the next holder showed the handoff note %q, want the first builder's summary.", note)
	}
	f.succeeded(t, secondStart, "finished")
	f.idle(t, second)

	// assign_task moves the stopped holder's task 1.3 to the second builder, whose next turn begins
	// with the task's brief.
	f.writeArguments(t, leadStart, "assign", map[string]any{"task_id": ids["1.3"], "worker_id": second})
	assigned := f.succeeded(t, leadStart, "assigned")
	if delivery := partThreeAText(assigned, "delivery"); delivery == "" {
		t.Fatalf("assign_task returned %v, want how the brief was delivered.", assigned)
	}
	f.waitPrompt(t, secondStart, "the second builder's message with task 1.3", "Your task is 1.3: Printer", ids["1.3"])
	printer := f.task(t, project, "1.3", "task 1.3 held by the second builder", func(task *webv1.Task) bool {
		return task.GetState() == webv1.TaskState_TASK_STATE_CLAIMED && task.GetHolderAgentId() == second && !task.GetHolderEnded()
	})
	if !slices.ContainsFunc(printer.GetHistory(), func(event *webv1.TaskEvent) bool {
		return event.GetKind() == webv1.TaskEventKind_TASK_EVENT_KIND_HOLDER_ENDED && event.GetAgentId() == builder
	}) || !slices.ContainsFunc(printer.GetHistory(), func(event *webv1.TaskEvent) bool {
		return event.GetKind() == webv1.TaskEventKind_TASK_EVENT_KIND_ASSIGNED && event.GetAgentId() == second
	}) {
		t.Fatal("The history of task 1.3 does not record that its holder ended and that the lead gave it to the second builder.")
	}
	if strings.Contains(printer.GetHandoffNote(), handoffNote) {
		t.Fatal("Task 1.3 carries the note of another task's handoff.")
	}

	// A build cannot finish against a commit absent from the checkout.
	f.writeArguments(t, secondStart, "bad-commit", map[string]any{"task_id": ids["1.3"], "outcome": "complete", "summary": "The printer emits code.", "commit": strings.Repeat("a", 40), "files_changed": []string{"printer.go"}})
	record := f.called(t, secondStart, "unobserved")
	task := partThreeALabel(f.tasks(t, project), "1.3")
	if !record.refused() || !strings.Contains(record.text(), "head of a clean checkout") || task.GetState() != webv1.TaskState_TASK_STATE_CLAIMED || task.GetHolderAgentId() != second || task.GetCommit() != "" {
		t.Fatalf("Unobserved commit returned %q and left task %v", record.text(), task)
	}
}
