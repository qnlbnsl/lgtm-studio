package linktest

import (
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The checks LB6 and LB7 of sprint B on a machine with only Claude Code signed in: the review of a
// finished tests task is refused, the lead asks the owner for a reviewer of the same vendor with
// ask_owner, and the acceptance lets one such reviewer start. The permission holds the model that the
// owner saw and the work: a change of the model while the question is open and a change of the review
// after the answer each end it, and the lead asks again. The test writer that finished the tests task cannot hold its
// review, and is refused the build task that names its tests, by claim_task and by assign_task.
//
// The rule "other required" comes from a kept copy of the sprint's workflow, because the server
// has no setting for a folder of workflow files yet. The case starts a server, a runner, a lead, a
// test writer and a reviewer, so it takes longer than 20 seconds on a loaded host; it waits for no
// limit of the product.
func TestPartThreeBOneVendor(t *testing.T) {
	t.Parallel()
	f := newPartThreeBFixture(t)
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
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "writer-started", ArgumentsFile: "start-writer"}),
				sevenCall(sprintSevenCall{Tool: "assign_task", Result: "assigned-build", ArgumentsFile: "assign-build"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "required", ArgumentsFile: "start-required"}),
				sevenCall(sprintSevenCall{Tool: "ask_owner", Result: "asked", ArgumentsFile: "ask"}),
				sevenText("the lead asked the owner"),
			}, {
				sevenCall(sprintSevenCall{Tool: "ask_owner", Result: "asked-again", ArgumentsFile: "ask-again"}),
				sevenText("the lead asked for the changed model"),
			}, {
				sevenCall(sprintSevenCall{Tool: "update_task", Result: "updated", ArgumentsFile: "update"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "stale", ArgumentsFile: "start-stale"}),
				sevenCall(sprintSevenCall{Tool: "ask_owner", Result: "asked-last", ArgumentsFile: "ask-last"}),
				sevenText("the lead asked for the changed review"),
			}, {
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "preferred", ArgumentsFile: "start-preferred"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "second", ArgumentsFile: "start-second"}),
				sevenText("the lead started the review"),
			}}
		case 1:
			// The test writer finishes its tests, and then tries the build task and the review of
			// its own tests.
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "finish_task", Result: "finished", ArgumentsFile: "finish"}),
				sevenCall(sprintSevenCall{Tool: "claim_task", Result: "claimed-build", ArgumentsFile: "claim-build"}),
				sevenCall(sprintSevenCall{Tool: "claim_task", Result: "claimed-review", ArgumentsFile: "claim-review"}),
				sevenText("the test writer finished its tests"),
			}}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, "part three b one vendor goal")
	f.agree(t, project, leadStart)
	sprintID := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
	f.withoutTestRuns(t, sprintID)
	build := partThreeATask("Lexer", "build", []string{"lexer.go"})
	build["tests_task_id"] = "#1"
	f.writeArguments(t, leadStart, "tasks", map[string]any{"sprint_id": sprintID, "tasks": []any{
		partThreeATask("Lexer tests", "tests", []string{"lexer_test.go"}), build}})
	ids := partThreeATaskIDs(t, f.succeeded(t, leadStart, "added"))
	if task := partThreeALabel(f.tasks(t, project), "1.2"); task.GetTestsTaskId() != ids["1.1"] {
		t.Fatal("WatchTasks did not show build task 1.2 naming its tests task 1.1.")
	}
	start := partThreeAStartOnTask(ids["1.1"])
	start["role"] = "test_writer"
	f.writeArguments(t, leadStart, "start-writer", start)
	writer := partThreeAText(f.succeeded(t, leadStart, "writer-started"), "worker_id")
	writerStart, _ := f.startAgentOf(t, writer)

	// The test writer finishes its tests task, which goes to review.
	f.writeArguments(t, writerStart, "finish", map[string]any{"task_id": ids["1.1"], "outcome": "complete",
		"summary": "The lexer's tests are written.", "commit": sprintSevenGit(t, f.checkout, "rev-parse", "HEAD")})
	if state := partThreeAText(f.succeeded(t, writerStart, "finished"), "state"); state != "review" {
		t.Fatalf("finish_task of the tests task returned the state %q, want review.", state)
	}
	review := f.reviewOf(t, project, ids["1.1"])

	// LB7. The test writer is refused the build task that names its tests, by claim_task and by the
	// lead's assign_task.
	f.writeArguments(t, writerStart, "claim-build", map[string]any{"task_id": ids["1.2"]})
	f.refusedWith(t, writerStart, writer, "claimed-build", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_AUTHOR,
		func(request *linkv1.CallToolRequest) bool { return request.GetClaimTask().GetTaskId() == ids["1.2"] })
	f.writeArguments(t, leadStart, "assign-build", map[string]any{"task_id": ids["1.2"], "worker_id": writer})
	f.refusedWith(t, leadStart, lead, "assigned-build", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_AUTHOR,
		func(request *linkv1.CallToolRequest) bool { return request.GetAssignTask() != nil })

	// LB6. The test writer cannot hold the review of its own tests.
	f.writeArguments(t, writerStart, "claim-review", map[string]any{"task_id": review.GetId()})
	if sentence := f.refusedWith(t, writerStart, writer, "claimed-review", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_ROLE_MISMATCH,
		func(request *linkv1.CallToolRequest) bool {
			return request.GetClaimTask().GetTaskId() == review.GetId()
		},
	); !strings.Contains(sentence, "never reviews it") {
		t.Fatalf("The claim of the review of its own tests was refused with %q, want the rule that a holder never reviews its task.", sentence)
	}

	// LB6. Under "other required", the review cannot start without a harness of another vendor.
	f.keepChangedCopy(t, sprintID, func(workflow map[string]any) {
		partThreeBSetReviewVendor(t, workflow, webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_REQUIRED)
	})
	f.writeArguments(t, leadStart, "start-required", map[string]any{"role": "reviewer", "task_id": review.GetId()})
	if sentence := f.refusedWith(t, leadStart, lead, "required", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_OTHER_VENDOR,
		func(request *linkv1.CallToolRequest) bool {
			return request.GetStartWorker().GetRole() == linkv1.WorkerRole_WORKER_ROLE_REVIEWER
		}); !strings.Contains(sentence, "same_vendor_review") {
		t.Fatalf("The refusal %q does not say how to ask the owner.", sentence)
	}

	// The lead asks the owner, and the review's model changes before the answer. The acceptance gives
	// no permission, and the lead asks again.
	ask := func(name, result string) string {
		t.Helper()
		f.writeArguments(t, leadStart, name, map[string]any{"question": "May the author's vendor review its tests?",
			"task_id": review.GetId(), "same_vendor_review": true})
		return partThreeAText(f.succeeded(t, leadStart, result), "request_id")
	}
	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	accept := func(id, model string) {
		t.Helper()
		answered, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: id,
			Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}})
		if err != nil || answered.GetTaskId() != review.GetId() || answered.GetSameVendorReviewer().GetHarness() != "claude" ||
			model != "" && answered.GetSameVendorReviewer().GetModelId() != model {
			t.Fatalf("The owner's acceptance returned %v (%v).", answered, err)
		}
	}
	// told waits for the message of an answer and returns the part after the mark.
	told := func(mark string, skip ...string) string {
		t.Helper()
		var rest string
		f.waitThread(t, lead, "the message with "+mark, func(items []*webv1.ThreadItem) bool {
			for _, item := range items {
				_, after, found := strings.Cut(item.GetText(), mark)
				after, _, _ = strings.Cut(after, `"`)
				if found && !slices.Contains(skip, after) {
					rest = after
					return true
				}
			}
			return false
		})
		return rest
	}
	const grantMark = `user_model_grant_id "`
	asked := ask("ask", "asked")
	saveSettingsModel(t, f.server, &project, &webv1.ModelWorkKey{WorkKind: webv1.ModelWorkKind_MODEL_WORK_KIND_REVIEWER, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_ANY,
		Complexity: webv1.ModelComplexity(review.GetComplexity()) + webv1.ModelComplexity_MODEL_COMPLEXITY_NONE}, settingsSonnet, "medium")
	accept(asked, "")
	told("the chosen reviewer changed after your question")

	// The second permission holds the changed model. The lead then changes the review itself, so the
	// start is refused and says to ask again.
	accept(ask("ask-again", "asked-again"), settingsSonnet)
	stale := told(grantMark)
	f.writeArguments(t, leadStart, "update", map[string]any{"task_id": review.GetId(), "done_when": "Every token has a test, and so does the end of the file."})
	f.succeeded(t, leadStart, "updated")
	f.writeArguments(t, leadStart, "start-stale", map[string]any{"role": "reviewer", "task_id": review.GetId(), "user_model_grant_id": stale})
	if sentence := f.refusedWith(t, leadStart, lead, "stale", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_OTHER_VENDOR,
		func(request *linkv1.CallToolRequest) bool {
			return request.GetStartWorker().GetUserModelGrantId() == stale
		},
	); !strings.Contains(sentence, "Ask the owner again") {
		t.Fatalf("The refusal %q does not say to ask again.", sentence)
	}

	accept(ask("ask-last", "asked-last"), settingsSonnet)
	grant := told(grantMark, stale)
	f.writeArguments(t, leadStart, "start-preferred", map[string]any{"role": "reviewer", "task_id": review.GetId(),
		"user_model_grant_id": grant})
	started := f.succeeded(t, leadStart, "preferred")
	reviewer := partThreeAText(started, "worker_id")
	if partThreeAText(started, "harness") != "claude" || started["same_vendor"] != true {
		t.Fatalf("start_worker for the review returned %v, want a reviewer on Claude Code marked same_vendor.", started)
	}
	if _, command := f.startAgentOf(t, reviewer); command.GetHarness() != "claude" || command.GetModelId() != settingsSonnet {
		t.Fatalf("The reviewer started on %q with %q, want the allowed one.", command.GetHarness(), command.GetModelId())
	}
	f.task(t, project, review.GetLabel(), "the review held by the reviewer with the mark same_vendor", func(task *webv1.Task) bool {
		return task.GetState() == webv1.TaskState_TASK_STATE_CLAIMED && task.GetHolderAgentId() == reviewer && task.GetSameVendor()
	})
	// The permission covered one start.
	f.writeArguments(t, leadStart, "start-second", map[string]any{"role": "reviewer", "task_id": review.GetId(), "user_model_grant_id": grant})
	if record := f.called(t, leadStart, "second"); !record.refused() {
		t.Fatalf("A second start with the same permission returned %v.", record)
	}
}

// A task of the kind other can finish without a commit. The owner allows a review of the head that the
// runner read at the finish, and the reviewer starts there after the author's branch moved on.
func TestPartThreeBOneVendorWithoutACommit(t *testing.T) {
	t.Parallel()
	f := newPartThreeBFixture(t)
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
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "author-started", ArgumentsFile: "start-author"}),
				sevenCall(sprintSevenCall{Tool: "ask_owner", Result: "asked", ArgumentsFile: "ask"}),
				sevenText("the lead asked the owner"),
			}, {
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", ArgumentsFile: "start-reviewer"}),
				sevenText("the lead started the review"),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{
				{Where: "place"},
				sevenCall(sprintSevenCall{Tool: "finish_task", Result: "finished", ArgumentsFile: "finish"}),
				sevenText("the author finished"),
			}}
		case 2:
			config.Turns = [][]sprintSevenAction{{{Where: "place"}, sevenText("the reviewer read the work")}}
		}
		return config
	}
	_, leadStart, project := f.createLead(t, "one vendor without a commit goal")
	f.agree(t, project, leadStart)
	sprint := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
	f.withoutTestRuns(t, sprint)
	f.writeArguments(t, leadStart, "tasks", map[string]any{"sprint_id": sprint, "tasks": []any{
		partThreeATask("Lexer notes", "other", []string{"NOTES.md"}), partThreeATask("Lexer", "build", []string{"lexer.go"})}})
	task := partThreeATaskIDs(t, f.succeeded(t, leadStart, "added"))["1.1"]
	start := partThreeAStartOnTask(task)
	start["role"] = "builder"
	f.writeArguments(t, leadStart, "start-author", start)
	authorStart, _ := f.startAgentOf(t, partThreeAText(f.succeeded(t, leadStart, "author-started"), "worker_id"))
	folder := f.where(t, authorStart, "place").Folder
	finished := sprintSevenGit(t, folder, "rev-parse", "HEAD")
	f.writeArguments(t, authorStart, "finish", map[string]any{"task_id": task, "outcome": "complete", "summary": "The notes need no change."})
	if state := partThreeAText(f.succeeded(t, authorStart, "finished"), "state"); state != "review" {
		t.Fatalf("finish_task returned the state %q, want review.", state)
	}
	review := f.reviewOf(t, project, task).GetId()
	f.writeArguments(t, leadStart, "ask", map[string]any{"question": "May the author's vendor review it?", "task_id": review, "same_vendor_review": true})
	asked := partThreeAText(f.succeeded(t, leadStart, "asked"), "request_id")
	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: asked, Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}}); err != nil {
		t.Fatal(err)
	}
	restAWrite(t, folder, "NOTES.md", []byte("Written after the approval.\n"))
	sprintNineCommit(t, folder, "Later notes")
	f.writeArguments(t, leadStart, "start-reviewer", map[string]any{"role": "reviewer", "task_id": review,
		"user_model_grant_id": scalar[string](t, f.db, "SELECT id FROM model_policy_grants")})
	reviewerStart, command := f.startAgentOf(t, partThreeAText(f.succeeded(t, leadStart, "started"), "worker_id"))
	head := sprintSevenGit(t, f.where(t, reviewerStart, "place").Folder, "rev-parse", "HEAD")
	if command.GetWorktreeStartPoint() != finished || head != finished {
		t.Fatalf("The reviewer started at %q and reads %s, want the finished commit %s.", command.GetWorktreeStartPoint(), head, finished)
	}
}

// The review of a whole round reads the lead's branch. The owner allows a review of the head that the
// runner read when the lead asked, and the reviewer starts there after the lead's branch moved on.
func TestRoundReviewStartsAtTheAllowedCommit(t *testing.T) {
	t.Parallel()
	governed := newSweepFixture(t, time.Hour)
	configureGovernedLead(t, governed.sprintSixFixture, false)
	f := &partThreeCFixture{partThreeBFixture: governed.partThreeBFixture}
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				{Where: "place"},
				sevenWait(partThreeAAgreed),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Parser", "goal": "Parse the language."}}),
				sevenCall(sprintSevenCall{Tool: "start_review_round", Result: "round", ArgumentsFile: "open-round"}),
				sevenCall(sprintSevenCall{Tool: "add_tasks", Result: "added", ArgumentsFile: "tasks"}),
				sevenCall(sprintSevenCall{Tool: "ask_owner", Result: "asked", ArgumentsFile: "ask"}),
				sevenText("the lead asked the owner"),
			}, {
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "shared", ArgumentsFile: "start-shared"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", ArgumentsFile: "start-reviewer"}),
				sevenText("the lead started the review"),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{{Where: "place"}, sevenText("the reviewer read the work")}}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, "round with one vendor goal")
	folder := f.where(t, leadStart, "place").Folder
	f.agree(t, project, leadStart)
	sprint := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
	f.writeArguments(t, leadStart, "open-round", map[string]any{"sprint_id": sprint, "kind": "plan"})
	f.succeeded(t, leadStart, "round")
	allowed := sprintSevenGit(t, folder, "rev-parse", "HEAD")
	f.writeArguments(t, leadStart, "tasks", map[string]any{"sprint_id": sprint, "tasks": []any{partThreeCReviewTask("correctness")}})
	review := partThreeATaskIDs(t, f.succeeded(t, leadStart, "added"))["1.1"]
	f.writeArguments(t, leadStart, "ask", map[string]any{"question": "May the author's vendor review it?", "task_id": review, "same_vendor_review": true})
	asked := partThreeAText(f.succeeded(t, leadStart, "asked"), "request_id")
	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: asked, Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}}); err != nil {
		t.Fatal(err)
	}
	restAWrite(t, folder, "PLAN.md", []byte("Written after the approval.\n"))
	sprintNineCommit(t, folder, "Later plan")
	grant := scalar[string](t, f.db, "SELECT id FROM model_policy_grants")
	f.writeArguments(t, leadStart, "start-shared", map[string]any{"role": "reviewer", "task_id": review, "user_model_grant_id": grant, "in_lead_checkout": true})
	if sentence := f.refusedWith(t, leadStart, lead, "shared", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		func(request *linkv1.CallToolRequest) bool { return request.GetStartWorker().GetInLeadCheckout() }); !strings.Contains(sentence, "Omit in_lead_checkout") {
		t.Fatalf("The start in the lead's checkout was refused with %q.", sentence)
	}
	f.writeArguments(t, leadStart, "start-reviewer", map[string]any{"role": "reviewer", "task_id": review, "user_model_grant_id": grant})
	reviewerStart, command := f.startAgentOf(t, partThreeAText(f.succeeded(t, leadStart, "started"), "worker_id"))
	head := sprintSevenGit(t, f.where(t, reviewerStart, "place").Folder, "rev-parse", "HEAD")
	if command.GetWorktreeStartPoint() != allowed || head != allowed {
		t.Fatalf("The reviewer started at %q and reads %s, want the allowed commit %s.", command.GetWorktreeStartPoint(), head, allowed)
	}
}
