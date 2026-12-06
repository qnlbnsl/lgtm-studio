package linktest

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The check LB5 of sprint B: a Claude Code builder finishes a build task with a commit, the server
// adds a review task, and the lead's start_worker without a harness starts the reviewer on Codex in
// a worktree made from the builder's commit. A request for changes returns the task to its
// builder, whose next turn begins with the review's summary, and a pass makes the task done.
//
// The machine runs Claude Code and Codex, as on the fixture of sprint 8. The case starts a server,
// a client, a lead, a builder and a reviewer, so it takes longer than 20 seconds on a loaded host;
// it waits for no limit of the product.
func TestPartThreeBReview(t *testing.T) {
	const changes = "Fix the off-by-one in the lexer's last token."
	f := newPartThreeBCodexFixture(t)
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
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "builder-started", ArgumentsFile: "start-builder"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "reviewer-started", ArgumentsFile: "start-reviewer"}),
				sevenCall(sprintSevenCall{Tool: "assign_task", Result: "assigned", ArgumentsFile: "assign"}),
				sevenText("the lead had its builder's work reviewed"),
			}}
		case 1:
			// The builder reports its worktree and finishes its task. Its next turn begins with the
			// review's request for changes, and it finishes the task again.
			config.Turns = [][]sprintSevenAction{
				{{Where: "builder-where"}, sevenCall(sprintSevenCall{Tool: "finish_task", Result: "finished", ArgumentsFile: "finish"}),
					sevenText("the builder finished its task")},
				{sevenCall(sprintSevenCall{Tool: "finish_task", Result: "finished-again", ArgumentsFile: "finish-again"}),
					sevenText("the builder made the changes")},
			}
		case 2:
			// The Codex reviewer reports its worktree and asks for changes. In its next turn it
			// reviews the changed work and passes it.
			config.Turns = [][]sprintSevenAction{
				{{Where: "reviewer-where"}, sevenCall(sprintSevenCall{Tool: "finish_task", Result: "reviewed", ArgumentsFile: "review"}),
					sevenText("the reviewer asked for changes")},
				{sevenCall(sprintSevenCall{Tool: "finish_task", Result: "passed", ArgumentsFile: "review-pass"}),
					sevenText("the reviewer passed the work")},
			}
		}
		return config
	}
	_, leadStart, project := f.createLead(t, "part three b review goal")
	f.agree(t, project, leadStart)
	sprintID := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
	// The gate of a passing test run (rule 57 of the testing client) holds a build task while the
	// switch tests is on. This check is of the review, so the sprint's copy turns the switch off,
	// and the paired checks of the testing client check the gate.
	f.keepChangedCopy(t, sprintID, func(workflow map[string]any) {
		workflow["settings"].(map[string]any)["tests"] = false
	})
	f.writeArguments(t, leadStart, "tasks", map[string]any{"sprint_id": sprintID, "tasks": []any{
		partThreeATask("Lexer", "build", []string{"lexer.go"})}})
	lexer := partThreeATaskIDs(t, f.succeeded(t, leadStart, "added"))["1.1"]
	f.writeArguments(t, leadStart, "start-builder", partThreeAStartOnTask(lexer))
	builder := partThreeAText(f.succeeded(t, leadStart, "builder-started"), "worker_id")
	builderStart, builderCommand := f.startAgentOf(t, builder)
	if builderCommand.GetHarness() != "claude" {
		t.Fatalf("The builder started on %q, want Claude Code.", builderCommand.GetHarness())
	}

	// LB5. The builder commits its work and finishes the build task with the commit. The task goes
	// to review, and the server adds a review task for it.
	builderFolder := sprintSevenRealPath(t, f.where(t, builderStart, "builder-where").Folder)
	if os.WriteFile(filepath.Join(builderFolder, "lexer.go"), []byte("package lexer\n"), 0o600) != nil {
		t.Fatal("Could not write the builder's file.")
	}
	commit := sprintNineCommit(t, builderFolder, "The builder's lexer")
	f.writeArguments(t, builderStart, "finish", map[string]any{"task_id": lexer, "outcome": "complete",
		"summary": "The lexer reads every token.", "commit": commit})
	if state := partThreeAText(f.succeeded(t, builderStart, "finished"), "state"); state != "review" {
		t.Fatalf("finish_task of the build task returned the state %q, want review.", state)
	}
	review := f.reviewOf(t, project, lexer)
	if review.GetLabel() != "1.2" || review.GetTitle() != "Review 1.1" || review.GetComplexity() != webv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM {
		t.Fatalf("The review task is %s %q of complexity %s, want 1.2 \"Review 1.1\" of the build task's complexity.",
			review.GetLabel(), review.GetTitle(), review.GetComplexity())
	}
	if task := partThreeALabel(f.tasks(t, project), "1.1"); task.GetState() != webv1.TaskState_TASK_STATE_REVIEW ||
		task.GetHolderAgentId() != builder || !slices.Contains(task.GetReviewTaskIds(), review.GetId()) {
		t.Fatal("WatchTasks did not show task 1.1 in review, held by its builder, with its review task.")
	}

	// LB5. start_worker for the review task without a harness starts the reviewer on Codex, in a
	// worktree made from the builder's commit.
	f.writeArguments(t, leadStart, "start-reviewer", map[string]any{"role": "reviewer", "task_id": review.GetId()})
	started := f.succeeded(t, leadStart, "reviewer-started")
	reviewer := partThreeAText(started, "worker_id")
	if partThreeAText(started, "harness") != "codex" || started["same_vendor"] == true {
		t.Fatalf("start_worker for the review task returned %v, want a reviewer on Codex, not on the builder's vendor.", started)
	}
	reviewerStart, reviewerCommand := f.startAgentOf(t, reviewer)
	if reviewerCommand.GetHarness() != "codex" || reviewerCommand.GetWorktreeStartPoint() != commit {
		t.Fatalf("The reviewer's start runs on %q from %q, want Codex from the builder's commit.",
			reviewerCommand.GetHarness(), reviewerCommand.GetWorktreeStartPoint())
	}
	if seen := f.where(t, reviewerStart, "reviewer-where"); seen.Error != "" || seen.Head != commit ||
		sprintSevenRealPath(t, seen.Folder) == builderFolder {
		t.Fatalf("The reviewer's worktree holds %s, want a worktree of its own at the builder's commit %s.", seen.Head, commit)
	}

	// LB5. The reviewer asks for changes. Task 1.1 returns to its builder, whose next turn begins
	// with the review's summary.
	f.writeArguments(t, reviewerStart, "review", map[string]any{"task_id": review.GetId(), "outcome": "complete",
		"summary": changes, "verdict": "changes", "grade": 6, "flags": []any{"unverified_claim"}})
	if state := partThreeAText(f.succeeded(t, reviewerStart, "reviewed"), "state"); state != "done" {
		t.Fatalf("The reviewer's finish_task returned the state %q, want done.", state)
	}
	f.task(t, project, "1.1", "task 1.1 returned to its builder", func(task *webv1.Task) bool {
		return task.GetState() == webv1.TaskState_TASK_STATE_CLAIMED && task.GetHolderAgentId() == builder
	})
	f.waitPrompt(t, builderStart, "the builder's turn with the review's summary", "asks for changes", changes)
	finished := partThreeALabel(f.tasks(t, project), "1.2")
	if finished.GetVerdict() != webv1.ReviewVerdict_REVIEW_VERDICT_CHANGES || finished.GetGrade() != 6 ||
		!slices.Equal(finished.GetFlags(), []webv1.LedgerFlag{webv1.LedgerFlag_LEDGER_FLAG_UNVERIFIED_CLAIM}) ||
		finished.GetSameVendor() {
		t.Fatal("WatchTasks did not show the review's verdict, grade and flag, on another vendor than the builder's.")
	}

	// LB5. The builder finishes again, a second review task appears, and the lead gives it to the
	// reviewer. The reviewer's pass makes task 1.1 done.
	f.writeArguments(t, builderStart, "finish-again", map[string]any{"task_id": lexer, "outcome": "complete",
		"summary": "The last token is read.", "commit": commit})
	if state := partThreeAText(f.succeeded(t, builderStart, "finished-again"), "state"); state != "review" {
		t.Fatalf("The builder's second finish_task returned the state %q, want review.", state)
	}
	again := f.reviewOf(t, project, lexer, review.GetId())
	f.writeArguments(t, leadStart, "assign", map[string]any{"task_id": again.GetId(), "worker_id": reviewer})
	f.succeeded(t, leadStart, "assigned")
	f.writeArguments(t, reviewerStart, "review-pass", map[string]any{"task_id": again.GetId(), "outcome": "complete",
		"summary": "The lexer is right.", "verdict": "pass", "grade": 9})
	f.succeeded(t, reviewerStart, "passed")
	f.task(t, project, "1.1", "task 1.1 done after the review's pass", func(task *webv1.Task) bool {
		return task.GetState() == webv1.TaskState_TASK_STATE_DONE &&
			slices.ContainsFunc(task.GetHistory(), func(event *webv1.TaskEvent) bool {
				return event.GetKind() == webv1.TaskEventKind_TASK_EVENT_KIND_REVIEWED && event.GetAgentId() == reviewer
			})
	})
}
