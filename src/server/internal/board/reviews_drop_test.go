package board

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A review task that the server added for a subject in review is not dropped (finding M2 of the
// review of stage 1, part 3). Only its verdict moves the subject out of review, so a drop would
// leave the subject in review for good and hold the gates tasks_done and review_closed. A review
// task that the lead added without a subject is still dropped.
func TestReviewOfASubjectIsNotDropped(t *testing.T) {
	t.Parallel()
	f := newReviewFixture(t)
	sprint := f.plan(lead, "Dropped review")
	refs := f.add(sprint.GetSprintId(), build("the store", []string{"store.go"}),
		&linkv1.TaskSpec{Title: "a review by hand", Brief: "Read the store.", Kind: linkv1.TaskKind_TASK_KIND_REVIEW, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM})
	buildID, byHand := refs[0].GetTaskId(), refs[1].GetTaskId()
	if _, err := f.claim(builder1, proto.String(buildID)); err != nil {
		t.Fatalf("The builder could not claim the build task: %v", err)
	}
	f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: buildID, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Built."})
	reviews := f.task(buildID).GetReviewTaskIds()
	if len(reviews) != 1 {
		t.Fatalf("The build task has the reviews %v, want one.", reviews)
	}

	drop := func(id string) func(context.Context, *store.Tx) (*linkv1.UpdateTaskResult, error) {
		return func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateTaskResult, error) {
			return f.board.UpdateTask(ctx, tx, lead, &linkv1.UpdateTaskRequest{TaskId: id, Drop: true})
		}
	}
	refused(f, "The drop of the review of a subject in review", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE, drop(reviews[0]))
	if got := f.task(reviews[0]); got.GetState() != webv1.TaskState_TASK_STATE_QUEUED {
		t.Errorf("After the refused drop the review task is %v, want queued.", got.GetState())
	}
	if got := f.task(buildID); got.GetState() != webv1.TaskState_TASK_STATE_REVIEW || got.GetHolderAgentId() != builder1 {
		t.Errorf("After the refused drop the build task is %v held by %q, want review held by %s.", got.GetState(), got.GetHolderAgentId(), builder1)
	}
	if got := must(f, "The drop of a review task without a subject", drop(byHand)); got.GetTask().GetState() != linkv1.TaskState_TASK_STATE_DROPPED {
		t.Errorf("The review task added by hand is %v after its drop, want dropped.", got.GetTask().GetState())
	}
}
