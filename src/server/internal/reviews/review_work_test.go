package reviews

import (
	"context"
	"errors"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A review of a round covers its sprint, so the version of its work changes with the sprint, its
// tasks and the end result, and with the review's own instructions.
func TestRoundReviewWorkFollowsTheSprint(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprint := f.plan()
	var built string
	f.write("The build task could not be added", func(ctx context.Context, tx *store.Tx) error {
		added, err := f.work.AddTasks(ctx, tx, lead, &linkv1.AddTasksRequest{SprintId: sprint, Tasks: []*linkv1.TaskSpec{{
			Title: "Lexer", Brief: "Build the lexer.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Files: []string{"lexer.go"}, DoneWhen: "Its checks pass.",
			Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM,
		}}})
		if err == nil {
			built = added.GetTasks()[0].GetTaskId()
		}
		return err
	})
	f.start(sprint, linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PLAN)
	review := f.addReview(sprint, reviewers[0])
	work := func() (version string) {
		f.write("The version of the work could not be read", func(ctx context.Context, tx *store.Tx) (err error) {
			version, err = board.ReviewWork(ctx, tx, review)
			return err
		})
		return version
	}
	last := work()
	if last == "" || work() != last {
		t.Fatal("The same work has two versions.")
	}
	for _, change := range []struct{ what, query, id string }{
		{"the goal of the sprint", "UPDATE sprints SET goal = 'Another goal.' WHERE id = $1", sprint},
		{"the brief of a task", "UPDATE tasks SET brief = 'Another brief.' WHERE id = $1", built},
		{"the checks of a task", "UPDATE tasks SET done_when = 'Another check.' WHERE id = $1", built},
		{"the commit of a task", "UPDATE tasks SET commit = '1111111111111111111111111111111111111111' WHERE id = $1", built},
		{"the observed head of a task without a commit", "UPDATE tasks SET commit = NULL, head_commit = '2222222222222222222222222222222222222222' WHERE id = $1", built},
		{"the end result", "UPDATE project_stages SET end_result_revision = end_result_revision + 1 WHERE project_id = $1", "p1"},
		{"the brief of the review", "UPDATE tasks SET brief = 'Another lens.' WHERE id = $1", review},
	} {
		f.write("The change failed: "+change.what, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, change.query, change.id)
			return err
		})
		if next := work(); next == last {
			t.Errorf("A change of %s keeps the version of the work.", change.what)
		} else {
			last = next
		}
	}

	// Finished work whose commit is unknown has no version that the owner could allow.
	f.write("The task could not lose its commit", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE tasks SET outcome = $2, head_commit = NULL WHERE id = $1", built, int32(linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE)); err != nil {
			return err
		}
		var refusal *board.Refusal
		if version, err := board.ReviewWork(ctx, tx, review); !errors.As(err, &refusal) || version != "" {
			t.Errorf("The unknown commit gives the version %q and the error %v, want a refusal.", version, err)
		}
		return nil
	})
}
