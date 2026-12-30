package reviews

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func (f *fixture) productSprint() string {
	f.t.Helper()
	id := f.plan()
	for _, phase := range []string{"build", "verify", "review"} {
		if err := f.moveSprint(id, phase); err != nil {
			f.t.Fatal(err)
		}
	}
	return id
}

func (f *fixture) expectIncomplete(round *linkv1.StartReviewRoundResult) {
	f.t.Helper()
	refused(f, "close an incomplete round", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE,
		func(ctx context.Context, tx *store.Tx) (*linkv1.CloseReviewRoundResult, error) {
			return f.reviews.CloseRound(ctx, tx, lead, &linkv1.CloseReviewRoundRequest{SeriesId: round.SeriesId, Round: round.Round})
		})
	if f.series(round.SeriesId).GetRounds()[round.Round-1].ClosedAt != nil {
		f.t.Fatal("Refusing to close the round wrote a closing time.")
	}
}

func TestEmptyFollowupDoesNotClearProductDefect(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprint := f.productSprint()
	first := f.start(sprint, prodK)
	f.expectIncomplete(first)
	f.round(sprint, []*linkv1.Finding{product("E1", 200)})
	if int32(f.close(first.SeriesId, 1).GetState()) != stateOpen {
		t.Fatal("A major defect did not hold the product review.")
	}

	second := f.start(sprint, prodK)
	f.expectIncomplete(second)
	if err := f.moveSprint(sprint, "handover"); err == nil {
		t.Fatal("An empty follow-up allowed handover.")
	}
	task := f.addReview(sprint, reviewers[0])
	refused(f, "complete with no verdict", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		func(ctx context.Context, tx *store.Tx) (*Finish, error) {
			return CheckFinish(ctx, tx, reviewers[0], &linkv1.FinishTaskRequest{
				TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "No verdict."})
		})
	must(f, "record a blocked task", func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
		return f.work.FinishTask(ctx, tx, reviewers[0], &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_BLOCKED, Summary: "The environment is unavailable."})
	})
	f.expectIncomplete(second)
	must(f, "drop the blocked task", func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateTaskResult, error) {
		return f.work.UpdateTask(ctx, tx, lead, &linkv1.UpdateTaskRequest{TaskId: task, Drop: true})
	})
	f.expectIncomplete(second)
	f.round(sprint, nil)
	if int32(f.close(second.SeriesId, 2).GetState()) != stateOpen {
		t.Fatal("A dropped assignment counted as a pass.")
	}
	third := f.start(sprint, prodK)
	f.round(sprint, nil)
	if int32(f.close(third.SeriesId, 3).GetState()) != stateClean {
		t.Fatal("A completed retest failed to close the series.")
	}
	if err := f.moveSprint(sprint, "handover"); err != nil {
		t.Fatal(err)
	}
}

func TestRoundKeepsDissentAndInvalidatesStaleVerdicts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprint := f.productSprint()
	round := f.start(sprint, prodK)
	f.round(sprint, nil)
	task := f.addReview(sprint, reviewers[1])
	must(f, "request changes without a scored finding", func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
		return f.work.FinishTask(ctx, tx, reviewers[1], &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
			Summary: "Search missed the new record.", Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES})
	})
	if int32(f.close(round.SeriesId, round.Round).GetState()) != stateOpen {
		t.Fatal("A passing reviewer masked another reviewer's request for changes.")
	}
	round = f.start(sprint, prodK)
	f.round(sprint, nil)
	f.updatePlan(sprint, "Changed during review.", "")
	if int32(f.close(round.SeriesId, round.Round).GetState()) != stateOpen {
		t.Fatal("The round approved work it never saw.")
	}
	round = f.start(sprint, prodK)
	f.round(sprint, nil)
	if int32(f.close(round.SeriesId, round.Round).GetState()) != stateClean {
		t.Fatal("The new review failed to clear the repaired sprint.")
	}
	current := func(want bool) {
		t.Helper()
		if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			got, err := board.ProductReviewCurrent(ctx, tx, sprint)
			if got != want {
				t.Fatalf("Product review current = %t, want %t.", got, want)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	current(true)
	must(f, "add a late task", func(ctx context.Context, tx *store.Tx) (*linkv1.AddTasksResult, error) {
		return f.work.AddTasks(ctx, tx, lead, &linkv1.AddTasksRequest{SprintId: sprint, Tasks: []*linkv1.TaskSpec{{
			Title: "Late change", Brief: "Add a new function.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM,
		}}})
	})
	current(false)
	if err := f.moveSprint(sprint, "handover"); err == nil || !strings.Contains(err.Error(), "not done") {
		t.Fatalf("Late task at handover: %v", err)
	}
	f.write("Simulate completion of the new task", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE tasks SET state='done' WHERE sprint_id=$1 AND kind=1", sprint)
		return err
	})
	if err := f.moveSprint(sprint, "handover"); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("Stale review at handover: %v", err)
	}
}

func TestSQLiteProductReviewRequiresEveryCurrentStatement(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "reviews.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(t.Context()); err != nil {
		db.Close()
		t.Fatal(err)
	}
	f := fixtureWithDatabase(t, db, board.Migrations())
	sprint := f.productSprint()
	must(f, "assign the statements", func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateSprintResult, error) {
		return f.work.UpdateSprint(ctx, tx, lead, &linkv1.UpdateSprintRequest{SprintId: sprint, Statements: &linkv1.StatementNumbers{Numbers: []uint32{1, 2}}})
	})
	first := acceptance.Checks("p1/E1/1", "The owner signs in with a password.", "")[0].Id
	second := acceptance.Checks("p1/E2/1", "The board shows every sprint.", "")[0].Id
	round := f.start(sprint, prodK)
	f.expectIncomplete(round)
	task := f.addReview(sprint, reviewers[0])
	brief := must(f, "read product review brief", func(ctx context.Context, tx *store.Tx) (string, error) {
		return board.Brief(ctx, tx, task)
	})
	if !strings.Contains(brief, first) || !strings.Contains(brief, second) {
		t.Fatal("The review brief omitted an assigned check.")
	}
	req := &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
		Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, Summary: first + ": Signed in with a password."}
	check := func(ctx context.Context, tx *store.Tx) (*Finish, error) {
		return CheckFinish(ctx, tx, reviewers[0], req)
	}
	refused(f, "omit a required check", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, check)
	req.Summary += "\n" + second + ": Found all sprints on the board."
	must(f, "complete the review", func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
		finish, err := check(ctx, tx)
		if err != nil {
			return nil, err
		}
		result, err := f.work.FinishTask(ctx, tx, reviewers[0], req)
		if err != nil {
			return nil, err
		}
		return result, finish.Save(ctx, tx)
	})
	saved := must(f, "read the evidence of the review", func(ctx context.Context, tx *store.Tx) (string, error) {
		var saved string
		err := tx.QueryRow(ctx, "SELECT acceptance_result FROM tasks WHERE id=$1", task).Scan(&saved)
		return saved, err
	})
	for _, part := range []string{first, second, `"method":"reading"`, `"machine_id":"m1"`, `"harness":"`} {
		if !strings.Contains(saved, part) {
			t.Fatalf("The review lacks %s in %s", part, saved)
		}
	}
	if int32(f.close(round.SeriesId, round.Round).GetState()) != stateClean {
		t.Fatal("The product review remained open despite both results.")
	}
	f.write("Change an unrelated statement", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE end_result_statements SET revision=revision+1 WHERE number=3")
		return err
	})
	if err := f.moveSprint(sprint, "handover"); err != nil {
		t.Fatal(err)
	}
	f.write("Change a reviewed statement", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE end_result_statements SET revision=revision+1 WHERE number=1")
		return err
	})
	current := must(f, "recheck the product", func(ctx context.Context, tx *store.Tx) (bool, error) {
		return board.ProductReviewCurrent(ctx, tx, sprint)
	})
	if current {
		t.Fatal("The old review carried over to new scope.")
	}
}

func TestProductPassRequiresOriginalCandidate(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprint := f.productSprint()
	f.start(sprint, prodK)
	task := f.addReview(sprint, reviewers[0])
	f.updatePlan(sprint, "Changed during review.", "")
	refused(f, "pass an obsolete submission", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, func(ctx context.Context, tx *store.Tx) (*Finish, error) {
		return CheckFinish(ctx, tx, reviewers[0], &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, Summary: "I checked every item."})
	})
}
