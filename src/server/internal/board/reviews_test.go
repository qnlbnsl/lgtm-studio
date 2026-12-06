package board

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The commits of the review fixture.
var (
	testsCommit = strings.Repeat("a", 40)
	buildCommit = strings.Repeat("b", 40)
)

// reviewFixture adds a reviewer, a builder of project p2's lead, and the branch of each worker. The
// builder of p1 runs on Claude Code and the test writer and the reviewer on Codex.
func newReviewFixture(t *testing.T) *fixture {
	return newReviewFixtureAt(t, workflow.Migrations(), Migrations())
}

// newReviewFixtureAt is newReviewFixture with the schema at the given migrations.
func newReviewFixtureAt(t *testing.T, migrations ...store.Migrations) *fixture {
	f := newFixtureAt(t, migrations...)
	f.write("The review agents could not be added", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
ALTER TABLE agents ADD COLUMN branch text;
UPDATE agents SET harness = 'claude', model_id = 'opus', branch = 'lgtm/builder-1-aaaaaa' WHERE id = 'builder-1';
UPDATE agents SET harness = 'codex', model_id = 'gpt-6.2-sol' WHERE id IN ('builder-2', 'tester-1');
INSERT INTO agents VALUES
    ('reviewer-1', 'p1', 'm1', 'Reviewer 1', 'reviewer', 'lead-1', 'codex', 'gpt-6.2-sol', 'high', 'idle', NULL),
    ('builder-3', 'p2', 'm1', 'Builder 1', 'builder', 'lead-2', 'claude', 'opus', 'high', 'idle', NULL),
    ('builder-4', 'p2', 'm1', 'Builder 2', 'builder', 'lead-2', 'claude', 'opus', 'high', 'idle', NULL)`)
		return err
	})
	return f
}

func (f *fixture) reviewOf(taskID string) (ReviewStart, bool) {
	f.t.Helper()
	var review ReviewStart
	var found bool
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		review, found, err = ReviewOf(ctx, tx, taskID)
		return err
	}); err != nil {
		f.t.Fatalf("The review could not be read: %v", err)
	}
	return review, found
}

// LB5 and LB7 on the Board: a complete build or tests task goes to review, and the server adds a
// review task whose brief holds the subject's brief, checks, summary and commit. The review task
// names the vendor and the start point of its reviewer. A pass makes the subject done; a request for
// changes returns it to its builder, who hears the review's summary, or blocks it when the builder
// holds another task. A build task names its tests task and depends on it, and the agent that wrote
// those tests never takes the build task.
func TestReviews(t *testing.T) {
	f := newReviewFixture(t)
	sprint := f.plan(lead, "Reviews")
	tests := &linkv1.TaskSpec{Title: "the tests", Brief: "Write the tests of the store.", Kind: linkv1.TaskKind_TASK_KIND_TESTS,
		Files: []string{"store_test.go"}, DoneWhen: "Each test fails on its assertion.",
		Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH}
	storeTask := build("the store", []string{"store.go"})
	storeTask.TestsTaskId = proto.String("#1")
	refs := f.add(sprint.GetSprintId(), tests, storeTask, build("the cache", []string{"cache.go"}))
	testsID, buildID, cacheID := refs[0].GetTaskId(), refs[1].GetTaskId(), refs[2].GetTaskId()
	if got := f.task(buildID); got.GetTestsTaskId() != testsID || !slices.Contains(got.GetDependsOnTaskIds(), testsID) {
		t.Fatalf("The build task names the tests task %q and depends on %v; want %s in both.", got.GetTestsTaskId(), got.GetDependsOnTaskIds(), testsID)
	}
	notBuild := proto.CloneOf(tests)
	notBuild.TestsTaskId = proto.String(testsID)
	refused(f, "A tests task that names a tests task", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		func(ctx context.Context, tx *store.Tx) (*linkv1.AddTasksResult, error) {
			return f.board.AddTasks(ctx, tx, lead, &linkv1.AddTasksRequest{SprintId: sprint.GetSprintId(), Tasks: []*linkv1.TaskSpec{notBuild}})
		})
	wrongKind := build("the view", []string{"view.go"})
	wrongKind.TestsTaskId = proto.String(cacheID)
	refused(f, "A build task that names a build task as its tests", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		func(ctx context.Context, tx *store.Tx) (*linkv1.AddTasksResult, error) {
			return f.board.AddTasks(ctx, tx, lead, &linkv1.AddTasksRequest{SprintId: sprint.GetSprintId(), Tasks: []*linkv1.TaskSpec{wrongKind}})
		})

	// The test writer finishes its tests: they go to review, and a review task appears.
	if _, err := f.claim(tester, proto.String(testsID)); err != nil {
		t.Fatalf("The test writer could not claim the tests: %v", err)
	}
	if got := f.finish(tester, &linkv1.FinishTaskRequest{TaskId: testsID, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
		Summary: "The tests are written.", Commit: proto.String(testsCommit)}); got.GetState() != linkv1.TaskState_TASK_STATE_REVIEW {
		t.Fatalf("The complete tests task is %v, want review.", got.GetState())
	}
	subject := f.task(testsID)
	if len(subject.GetReviewTaskIds()) != 1 || subject.GetHolderAgentId() != tester || subject.GetHolderVendor() != "openai" {
		t.Fatalf("The tests task has the reviews %v, holder %q of %q; want one review, held by %s of openai.",
			subject.GetReviewTaskIds(), subject.GetHolderAgentId(), subject.GetHolderVendor(), tester)
	}
	reviewID := subject.GetReviewTaskIds()[0]
	review := f.task(reviewID)
	if review.GetSubjectTaskId() != testsID || review.GetKind() != webv1.TaskKind_TASK_KIND_REVIEW || review.GetTitle() != "Review 1.1" ||
		review.GetComplexity() != webv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH || review.GetState() != webv1.TaskState_TASK_STATE_QUEUED {
		t.Fatalf("The review task is %v.", review)
	}
	for _, part := range []string{"Write the tests of the store.", "Each test fails on its assertion.", "The tests are written.", testsCommit} {
		if !strings.Contains(review.GetBrief(), part) {
			t.Errorf("The review's brief lacks %q:\n%s", part, review.GetBrief())
		}
	}
	if got, found := f.reviewOf(reviewID); !found || got.SubjectVendor != "openai" || got.StartPoint != testsCommit ||
		got.Rule != webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_PREFERRED {
		t.Fatalf("The review's start is %+v, found %v; want openai, the tests' commit, other preferred.", got, found)
	}
	if _, found := f.reviewOf(buildID); found {
		t.Fatal("A build task has the start of a review.")
	}

	// The reviewer takes the review by itself. It runs on the vendor of the tests' author, so the
	// review shows the same vendor. A finish without a verdict, or with a grade above 10, is refused.
	claimed, err := f.claim("reviewer-1", nil)
	if err != nil || claimed.GetTask().GetTask().GetTaskId() != reviewID {
		t.Fatalf("The reviewer's claim took %v (%v), want the review.", claimed.GetTask().GetTask().GetLabel(), err)
	}
	if !f.task(reviewID).GetSameVendor() {
		t.Error("A review of the author's vendor does not show the same vendor.")
	}
	finishReview := func(id string, verdict linkv1.ReviewVerdict, grade *uint32, flags ...linkv1.LedgerFlag) (*linkv1.FinishTaskResult, error) {
		return call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
			return f.board.FinishTask(ctx, tx, "reviewer-1", &linkv1.FinishTaskRequest{TaskId: id,
				Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "The review of " + id + ".", Verdict: verdict, Grade: grade, Flags: flags})
		})
	}
	for name, try := range map[string]func() (*linkv1.FinishTaskResult, error){
		"NoVerdict": func() (*linkv1.FinishTaskResult, error) { return finishReview(reviewID, 0, proto.Uint32(8)) },
		"GradeTooBig": func() (*linkv1.FinishTaskResult, error) {
			return finishReview(reviewID, linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, proto.Uint32(11))
		},
	} {
		if _, err := try(); err == nil {
			t.Errorf("%s: the review's finish was accepted.", name)
		}
	}
	if _, err := finishReview(reviewID, linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, proto.Uint32(8), linkv1.LedgerFlag_LEDGER_FLAG_STUB); err != nil {
		t.Fatalf("The pass was refused: %v", err)
	}
	if got := f.task(testsID); got.GetState() != webv1.TaskState_TASK_STATE_DONE ||
		lastEvent(got).GetKind() != webv1.TaskEventKind_TASK_EVENT_KIND_REVIEWED {
		t.Fatalf("After the pass the tests task is %v with the last event %v, want done and reviewed.", got.GetState(), lastEvent(got).GetKind())
	}
	if got := f.task(reviewID); got.GetVerdict() != webv1.ReviewVerdict_REVIEW_VERDICT_PASS || got.GetGrade() != 8 ||
		!slices.Equal(got.GetFlags(), []webv1.LedgerFlag{webv1.LedgerFlag_LEDGER_FLAG_STUB}) {
		t.Fatalf("The review shows %v, %d, %v; want pass, 8, stub.", got.GetVerdict(), got.GetGrade(), got.GetFlags())
	}

	// Tests first: the test writer never takes the build task of its tests, by a claim or from the
	// lead. A builder does.
	if _, err := f.claim(tester, proto.String(buildID)); !refusedAs(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_AUTHOR) {
		t.Errorf("The tests' author's claim of the build task returned %v, want tests author.", err)
	}
	refused(f, "The lead gives the build task to the tests' author", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_AUTHOR,
		func(ctx context.Context, tx *store.Tx) (Assigned, error) {
			return f.board.AssignTask(ctx, tx, lead, &linkv1.AssignTaskRequest{TaskId: buildID, WorkerId: tester})
		})
	if _, err := f.claim(builder1, proto.String(buildID)); err != nil {
		t.Fatalf("The builder could not claim the build task: %v", err)
	}

	// The builder finishes; the reviewer asks for changes; the task returns to the builder, who
	// hears the review's summary. The reviewer of a subject without a commit starts from its
	// holder's branch.
	f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: buildID, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Built without a commit."})
	second := f.task(buildID).GetReviewTaskIds()
	if len(second) != 1 {
		t.Fatalf("The build task has the reviews %v, want one.", second)
	}
	if got, _ := f.reviewOf(second[0]); got.SubjectVendor != "anthropic" || got.StartPoint != "lgtm/builder-1-aaaaaa" {
		t.Fatalf("The review of the build starts %+v, want anthropic from the builder's branch.", got)
	}
	if _, err := f.claim("reviewer-1", proto.String(second[0])); err != nil {
		t.Fatalf("The reviewer could not claim the second review: %v", err)
	}
	if f.task(second[0]).GetSameVendor() {
		t.Error("A Codex review of a Claude Code build shows the same vendor.")
	}
	f.told = nil
	if _, err := finishReview(second[0], linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES, proto.Uint32(4)); err != nil {
		t.Fatalf("The request for changes was refused: %v", err)
	}
	if got := f.task(buildID); got.GetState() != webv1.TaskState_TASK_STATE_CLAIMED || got.GetHolderAgentId() != builder1 {
		t.Fatalf("After the changes the build task is %v held by %q, want claimed by %s.", got.GetState(), got.GetHolderAgentId(), builder1)
	}
	if len(f.told) != 1 || !strings.HasPrefix(f.told[0], builder1+": ") || !strings.Contains(f.told[0], "The review of "+second[0]+".") {
		t.Fatalf("The builder was told %q, want the review's summary.", f.told)
	}

	// A second round: the builder holds another task when the changes come, so the task is blocked
	// and stays with the builder.
	f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: buildID, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
		Summary: "Built again.", Commit: proto.String(buildCommit)})
	third := f.task(buildID).GetReviewTaskIds()
	if len(third) != 2 {
		t.Fatalf("The build task has the reviews %v, want two.", third)
	}
	if _, err := f.claim(builder1, proto.String(cacheID)); err != nil {
		t.Fatalf("The builder could not claim another task while its task is in review: %v", err)
	}
	if _, err := f.claim("reviewer-1", proto.String(third[1])); err != nil {
		t.Fatalf("The reviewer could not claim the third review: %v", err)
	}
	if _, err := finishReview(third[1], linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES, proto.Uint32(5)); err != nil {
		t.Fatalf("The second request for changes was refused: %v", err)
	}
	if got := f.task(buildID); got.GetState() != webv1.TaskState_TASK_STATE_BLOCKED || got.GetHolderAgentId() != builder1 {
		t.Fatalf("The build task is %v held by %q, want blocked by %s.", got.GetState(), got.GetHolderAgentId(), builder1)
	}
}

// TestNoCapAndNoReview upgrades a sprint that had a lead's cap of points (the owner's decision of
// 2026-12-06, issue 1635, review finding 6). Before the upgrade the sprint kept the shipped workflow
// of revision 04a905fa with a cap of 5 points and no agent review, and its three tasks had 3 points
// each: the old check refused a second task to the team, because 6 points are above the cap. After
// the Workflow and Board migrations of this change, the team's workers claim the first and the
// second task, the lead assigns the third, and a complete task is done without a review.
func TestNoCapAndNoReview(t *testing.T) {
	f := newReviewFixtureAt(t, migrationsBefore(t, workflow.Migrations(), "0004_"), migrationsBefore(t, Migrations(), "0011_"))
	f.write("The third worker of the team could not be added", func(ctx context.Context, tx *store.Tx) error {
		// Before the upgrade a task had points. The column's default stands in for them while the
		// code of this change adds the tasks, and the update below gives each its 3 points.
		_, err := tx.Exec(ctx, `
INSERT INTO agents VALUES ('builder-5', 'p2', 'm1', 'Builder 3', 'builder', 'lead-2', 'claude', 'opus', 'high', 'idle', NULL);
ALTER TABLE tasks ALTER COLUMN points SET DEFAULT 0`)
		return err
	})
	sprint := f.plan("lead-2", "Capped")
	refs := must(f, "add_tasks", func(ctx context.Context, tx *store.Tx) (*linkv1.AddTasksResult, error) {
		return f.board.AddTasks(ctx, tx, "lead-2", &linkv1.AddTasksRequest{SprintId: sprint.GetSprintId(), Tasks: []*linkv1.TaskSpec{
			build("x", []string{"x.go"}), build("y", []string{"y.go"}), build("z", []string{"z.go"}),
		}})
	}).GetTasks()

	old, err := os.ReadFile("../workflow/testdata/build-loop-04a905fa.json")
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]any
	if err := json.Unmarshal(old, &file); err != nil {
		t.Fatal(err)
	}
	settings := file["settings"].(map[string]any)
	settings["lead_cap_points"], settings["agent_review"] = 5, false
	capped, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(capped)
	f.write("The sprint could not keep the capped workflow", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO workflow_copies (sha256, body) VALUES ($1, $2)", sum[:], capped); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE sprints SET workflow_sha256 = $2 WHERE id = $1", sprint.GetSprintId(), sum[:]); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE tasks SET points = 3 WHERE sprint_id = $1", sprint.GetSprintId())
		return err
	})
	if err := f.db.Migrate(t.Context(), workflow.Migrations(), Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}

	if _, err := f.claim("builder-3", proto.String(refs[0].GetTaskId())); err != nil {
		t.Fatalf("The first claim of the team was refused: %v", err)
	}
	if _, err := f.claim("builder-4", proto.String(refs[1].GetTaskId())); err != nil {
		t.Fatalf("The second claim of the team, above the old cap, was refused: %v", err)
	}
	must(f, "The assignment of a third task to the same team", func(ctx context.Context, tx *store.Tx) (Assigned, error) {
		return f.board.AssignTask(ctx, tx, "lead-2", &linkv1.AssignTaskRequest{TaskId: refs[2].GetTaskId(), WorkerId: "builder-5"})
	})
	for i, holder := range []string{"builder-3", "builder-4", "builder-5"} {
		if got := f.task(refs[i].GetTaskId()); got.GetState() != webv1.TaskState_TASK_STATE_CLAIMED || got.GetHolderAgentId() != holder {
			t.Fatalf("Task %d is %v held by %q, want claimed by %s.", i+1, got.GetState(), got.GetHolderAgentId(), holder)
		}
	}
	if got := f.finish("builder-3", &linkv1.FinishTaskRequest{TaskId: refs[0].GetTaskId(), Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
		Summary: "Done."}); got.GetState() != linkv1.TaskState_TASK_STATE_DONE {
		t.Fatalf("Without agent review a complete task is %v, want done.", got.GetState())
	}
	if got := f.task(refs[0].GetTaskId()); len(got.GetReviewTaskIds()) != 0 {
		t.Fatalf("Without agent review the task has the reviews %v.", got.GetReviewTaskIds())
	}
}

func refusedAs(err error, kind linkv1.ToolRefusalKind) bool {
	refusal, ok := err.(*Refusal)
	return ok && refusal.Kind == kind
}
