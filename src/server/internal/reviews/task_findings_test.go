package reviews

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// finish_task takes the findings of the review of a single task, also while a round of the sprint is
// open, and makes no finding record of the round for them (issue 2714).
func TestFindingsOfATaskReview(t *testing.T) {
	t.Parallel()
	t.Run("PostgreSQL", func(t *testing.T) { t.Parallel(); testTaskReviewFindings(t, newFixture(t)) })
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "reviews.db"))
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(t.Context()); err != nil {
			db.Close()
			t.Fatal(err)
		}
		testTaskReviewFindings(t, fixtureWithDatabase(t, db, board.Migrations()))
	})
}

func testTaskReviewFindings(t *testing.T, f *fixture) {
	f.write("add the builder", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO agents VALUES ('builder-1', 'p1', 'm1', 'Builder 1', 'builder', 'lead-1', 'claude', 'opus', 'high', 'working')")
		return err
	})
	sprint := f.plan()
	round := f.start(sprint, linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PLAN)
	task := must(f, "add_tasks", func(ctx context.Context, tx *store.Tx) (*linkv1.AddTasksResult, error) {
		return f.work.AddTasks(ctx, tx, lead, &linkv1.AddTasksRequest{SprintId: sprint, Tasks: []*linkv1.TaskSpec{{
			Title: "The store", Brief: "Build the store.", DoneWhen: "The store keeps a record.", Kind: linkv1.TaskKind_TASK_KIND_BUILD,
			Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW,
		}}})
	}).GetTasks()[0].GetTaskId()
	claim := func(worker, id string) {
		t.Helper()
		must(f, "claim_task", func(ctx context.Context, tx *store.Tx) (*linkv1.ClaimTaskResult, error) {
			return f.work.ClaimTask(ctx, tx, worker, &linkv1.ClaimTaskRequest{TaskId: &id})
		})
	}
	finish := func(ctx context.Context, tx *store.Tx, worker string, req *linkv1.FinishTaskRequest) (*linkv1.FinishTaskResult, error) {
		found, err := CheckFinish(ctx, tx, worker, req)
		if err != nil {
			return nil, err
		}
		result, err := f.work.FinishTask(ctx, tx, worker, req)
		if err != nil {
			return nil, err
		}
		return result, found.Save(ctx, tx)
	}
	claim("builder-1", task)
	commit := strings.Repeat("a", 40)
	found := []*linkv1.Finding{{Severity: linkv1.FindingSeverity_FINDING_SEVERITY_MINOR, Text: "The error names no field."}}
	refused(f, "findings of a build task", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
		return finish(ctx, tx, "builder-1", &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Built.", Findings: found})
	})
	must(f, "finish the build", func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
		return finish(ctx, tx, "builder-1", &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Built.",
			Commit: &commit, TreeId: &commit, HeadCommit: &commit})
	})
	var review string
	f.write("find the review", func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT id FROM tasks WHERE subject_task_id=$1", task).Scan(&review)
	})
	claim(reviewers[0], review)
	refusal := refused(f, "findings of a blocked review", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
		return finish(ctx, tx, reviewers[0], &linkv1.FinishTaskRequest{TaskId: review, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_BLOCKED, Summary: "It fails.", Findings: found})
	})
	if !strings.Contains(refusal, "outcome complete and the verdict changes") {
		t.Errorf("The refusal does not say how to ask for changes: %s", refusal)
	}
	must(f, "pass with a minor finding", func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
		return finish(ctx, tx, reviewers[0], &linkv1.FinishTaskRequest{TaskId: review, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
			Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, Grade: proto.Uint32(8), Summary: "The store kept the record.", Findings: found})
	})
	saved := must(f, "read_task", func(ctx context.Context, tx *store.Tx) (*linkv1.ReadTaskResult, error) {
		return f.work.ReadTask(ctx, tx, lead, &linkv1.ReadTaskRequest{TaskId: review})
	}).GetSummary()
	if !strings.Contains(saved, "- minor: The error names no field.") || !strings.Contains(saved, "The store kept the record.") {
		t.Errorf("The saved review is %q.", saved)
	}
	if records := f.series(round.GetSeriesId()).GetRounds()[0].GetFindings(); len(records) != 0 {
		t.Errorf("The round holds the findings %v.", records)
	}
}
