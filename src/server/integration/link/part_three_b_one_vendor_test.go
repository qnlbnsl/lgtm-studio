package linktest

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The checks LB6 and LB7 of sprint B on a machine with only Claude Code signed in: the review of a
// finished tests task is refused, the lead asks the owner for a reviewer of the same vendor with
// ask_owner, and the acceptance lets one such reviewer start. The test writer that finished the tests task cannot hold its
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
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "preferred", ArgumentsFile: "start-preferred"}),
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
	restore := f.keepChangedCopy(t, sprintID, func(workflow map[string]any) {
		partThreeBSetReviewVendor(t, workflow, webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_REQUIRED)
	})
	f.writeArguments(t, leadStart, "start-required", map[string]any{"role": "reviewer", "task_id": review.GetId()})
	if sentence := f.refusedWith(t, leadStart, lead, "required", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_OTHER_VENDOR,
		func(request *linkv1.CallToolRequest) bool {
			return request.GetStartWorker().GetRole() == linkv1.WorkerRole_WORKER_ROLE_REVIEWER
		}); !strings.Contains(sentence, "same_vendor_review") {
		t.Fatalf("The refusal %q does not say how to ask the owner.", sentence)
	}

	// The lead asks the owner, whose acceptance allows one reviewer of the same vendor for this review.
	restore()
	f.writeArguments(t, leadStart, "ask", map[string]any{"question": "May the author's vendor review its tests?",
		"task_id": review.GetId(), "same_vendor_review": true})
	asked := partThreeAText(f.succeeded(t, leadStart, "asked"), "request_id")
	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	answered, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: asked,
		Answer: &webv1.AnswerRequestRequest_Accept{Accept: true}})
	if err != nil || !answered.GetSameVendorReview() || answered.GetTaskId() != review.GetId() {
		t.Fatalf("The owner's acceptance returned %v (%v).", answered, err)
	}
	var grant string
	f.waitThread(t, lead, "the owner's permission for the review", func(items []*webv1.ThreadItem) bool {
		for _, item := range items {
			if _, rest, found := strings.Cut(item.GetText(), `user_model_grant_id "`); found && strings.Contains(item.GetText(), review.GetLabel()) {
				grant, _, _ = strings.Cut(rest, `"`)
			}
		}
		return grant != ""
	})
	f.writeArguments(t, leadStart, "start-preferred", map[string]any{"role": "reviewer", "task_id": review.GetId(),
		"user_model_grant_id": grant})
	started := f.succeeded(t, leadStart, "preferred")
	reviewer := partThreeAText(started, "worker_id")
	if partThreeAText(started, "harness") != "claude" || started["same_vendor"] != true {
		t.Fatalf("start_worker for the review returned %v, want a reviewer on Claude Code marked same_vendor.", started)
	}
	if _, command := f.startAgentOf(t, reviewer); command.GetHarness() != "claude" {
		t.Fatalf("The reviewer started on %q, want Claude Code.", command.GetHarness())
	}
	f.task(t, project, review.GetLabel(), "the review held by the reviewer with the mark same_vendor", func(task *webv1.Task) bool {
		return task.GetState() == webv1.TaskState_TASK_STATE_CLAIMED && task.GetHolderAgentId() == reviewer && task.GetSameVendor()
	})
}
