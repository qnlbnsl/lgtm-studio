package linktest

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestReviewUnobservedCommit(t *testing.T) {
	t.Parallel()

	f := newPartThreeBFixture(t)
	commit := strings.Repeat("a", 40)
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
				sevenText("the lead assigned the first task"),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{sevenCall(sprintSevenCall{Tool: "finish_task", Result: "finished", ArgumentsFile: "finish"}), sevenText("done")}}
		}
		return config
	}
	_, leadStart, project := f.createLead(t, "part three finish goal")
	f.agree(t, project, leadStart)
	sprintID := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
	f.keepChangedCopy(t, sprintID, func(workflow map[string]any) {
		settings := workflow["settings"].(map[string]any)
		settings["tests"], settings["agent_review"] = false, false
	})
	f.writeArguments(t, leadStart, "tasks", map[string]any{"sprint_id": sprintID, "tasks": []any{
		partThreeATask("Lexer", "build", []string{"lexer.go"}),
		partThreeATask("Parser", "other", []string{"parser.go"}),
		partThreeATask("Printer", "other", []string{"printer.go"}),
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

	record := f.called(t, builderStart, "finished")
	lexer := partThreeALabel(f.tasks(t, project), "1.1")
	if record.succeeded() || lexer.GetState() == webv1.TaskState_TASK_STATE_DONE {
		t.Fatalf("Task state %v, recorded commit %q, despite no such commit in the checkout.", lexer.GetState(), lexer.GetCommit())
	}
}
