package reviews

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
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

// The brief of a product review with many statements shows the same placeholder as every other brief,
// and a result that still holds a placeholder passes nothing (issue 2714).
func TestProductPassRefusesPlaceholders(t *testing.T) {
	t.Parallel()
	run := func(t *testing.T, f *fixture) {
		sprint := f.productSprint()
		// A sprint without statements has one check, its goal, and that check needs its line as well.
		round := f.start(sprint, prodK)
		single := f.addReview(sprint, reviewers[1])
		refusal := refused(f, "a grade in place of evidence", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, func(ctx context.Context, tx *store.Tx) (*Finish, error) {
			return CheckFinish(ctx, tx, reviewers[1], &linkv1.FinishTaskRequest{TaskId: single, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
				Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, Summary: "ship\nGrade: 8 B/M/m: 0/0/0 Flags: none"})
		})
		goal := acceptance.Checks("sprint/"+sprint, "Review the work.", "")[0].Id
		if !strings.HasSuffix(refusal, "Add these lines:\n"+goal+": "+acceptance.Placeholder) {
			t.Fatalf("The refusal does not end with the line to send: %q", refusal)
		}
		if err := f.finish(reviewers[1], single); err != nil {
			t.Fatalf("A product review with the evidence of its one check was refused: %v", err)
		}
		f.close(round.GetSeriesId(), round.GetRound())
		f.write("lengthen the scope", func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE end_result_statements SET text=text || $1", strings.Repeat(" More.", 330))
			return err
		})
		must(f, "assign the statements", func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateSprintResult, error) {
			return f.work.UpdateSprint(ctx, tx, lead, &linkv1.UpdateSprintRequest{SprintId: sprint, Statements: &linkv1.StatementNumbers{Numbers: []uint32{1, 2, 3, 4}}})
		})
		f.start(sprint, prodK)
		task := f.addReview(sprint, reviewers[0])
		pass := func(summary string) error {
			_, err := call(f, func(ctx context.Context, tx *store.Tx) (*Finish, error) {
				return CheckFinish(ctx, tx, reviewers[0], &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
					Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, Summary: summary})
			})
			return err
		}
		brief := must(f, "read the brief", func(ctx context.Context, tx *store.Tx) (string, error) { return board.Brief(ctx, tx, task) })
		if !strings.Contains(brief, "starting at scope_after 0") || !strings.Contains(brief, acceptance.Format) || strings.Contains(brief, "<observed evidence>") {
			t.Fatalf("The brief of the long review is %q.", brief)
		}
		var ids []string
		for line := range strings.Lines(brief) {
			if fields := strings.Fields(line); len(fields) == 2 && strings.HasPrefix(fields[0], "E") {
				ids = append(ids, fields[1])
			}
		}
		if len(ids) != 4 {
			t.Fatalf("The brief names the checks %v.", ids)
		}
		lines := func(result string) string { return strings.Join(ids, ": "+result+"\n") + ": " + result }
		if pass(lines(acceptance.Placeholder)) == nil || pass(lines("<observed evidence>")) == nil {
			t.Fatal("A placeholder passed as evidence.")
		}
		if err := pass(lines("Opened the page.")); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("PostgreSQL", func(t *testing.T) { t.Parallel(); run(t, newFixture(t)) })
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
		run(t, fixtureWithDatabase(t, db, board.Migrations()))
	})
}

func testTaskReviewFindings(t *testing.T, f *fixture) {
	f.write("add the builder", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state) VALUES ('builder-1', 'p1', 'm1', 'Builder 1', 'builder', 'lead-1', 'claude', 'opus', 'high', 'working')")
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
	evidence := acceptance.Checks("task/"+task, "The store keeps a record.", "")[0].Id
	claim(reviewers[0], review)
	refusal := refused(f, "findings of a blocked review", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
		return finish(ctx, tx, reviewers[0], &linkv1.FinishTaskRequest{TaskId: review, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_BLOCKED, Summary: "It fails.", Findings: found})
	})
	if !strings.Contains(refusal, "outcome complete and the verdict changes") {
		t.Errorf("The refusal does not say how to ask for changes: %s", refusal)
	}
	must(f, "pass with a minor finding", func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
		return finish(ctx, tx, reviewers[0], &linkv1.FinishTaskRequest{TaskId: review, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
			Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, Grade: proto.Uint32(8), Summary: evidence + ": The store kept the record.", Findings: found})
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
