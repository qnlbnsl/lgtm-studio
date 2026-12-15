package teams

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// LA3's notices: the notice of a turn names the task that the worker finished in that turn with its
// outcome, and says when the worker ends a turn, or ends, while it holds a task that it did not
// finish. A task finished in an earlier turn is not named again.
func TestNoticeTaskLines(t *testing.T) {
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "teams_notice_tasks"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	t.Cleanup(db.Close)
	write := func(what string, run func(context.Context, *store.Tx) error) {
		t.Helper()
		if err := db.Write(t.Context(), run); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	exec := func(what, sql string, args ...any) {
		t.Helper()
		write(what, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, sql, args...)
			return err
		})
	}
	exec("The stand-in tables could not be made", `
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL, lead_agent_id text NOT NULL,
    deleted boolean NOT NULL DEFAULT false, import_request_id text);
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL, name text NOT NULL,
    role text NOT NULL, started_by_agent_id text, harness text NOT NULL, model_id text, effort_id text, state text NOT NULL);
CREATE TABLE thread_items (agent_id text NOT NULL, number bigint NOT NULL, turn bigint NOT NULL, kind text NOT NULL,
    began_at timestamptz NOT NULL, PRIMARY KEY (agent_id, number));
INSERT INTO projects VALUES ('p1', 'r1', 'm1', 'lead-1');
INSERT INTO agents VALUES
    ('lead-1', 'p1', 'm1', 'Project lead', 'lead', NULL, 'claude', 'opus', 'high', 'working'),
    ('builder-1', 'p1', 'm1', 'Builder 1', 'builder', 'lead-1', 'claude', 'sonnet', 'medium', 'working')`)
	if err := db.Migrate(t.Context(), workflow.Migrations(), board.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}
	work := board.New(db, nil, workflow.NewService(db, workflow.New("", nil)))

	var taskIDs []string
	write("The lead could not plan", func(ctx context.Context, tx *store.Tx) error {
		// The owner agrees the end result, so that the project leaves 1 Define.
		// The project enters 1 Define as the write that creates a project makes it enter (issue 1894).
		if _, err := work.EnterFirstPhase(ctx, tx, "p1"); err != nil {
			return err
		}
		if err := work.AgreeEndResult(ctx, tx, "p1", 0); err != nil {
			return err
		}
		if _, err := work.WriteEndResult(ctx, tx, "lead-1", &linkv1.WriteEndResultRequest{ScreensChange: new(bool)}); err != nil {
			return err
		}
		sprint, err := work.PlanSprint(ctx, tx, "lead-1", &linkv1.PlanSprintRequest{Name: "Parser", Goal: "Parse."})
		if err != nil {
			return err
		}
		added, err := work.AddTasks(ctx, tx, "lead-1", &linkv1.AddTasksRequest{SprintId: sprint.GetSprintId(), Tasks: []*linkv1.TaskSpec{
			{Title: "Lexer", Brief: "Write the lexer.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM},
			{Title: "Parser", Brief: "Write the parser.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM},
		}})
		for _, task := range added.GetTasks() {
			taskIDs = append(taskIDs, task.GetTaskId())
		}
		return err
	})
	// Turn 1 begins, and in it the worker finishes task 1.1 and claims task 1.2.
	exec("Turn 1 could not begin", "INSERT INTO thread_items VALUES ('builder-1', 1, 1, 'user', transaction_timestamp())")
	write("The worker could not work", func(ctx context.Context, tx *store.Tx) error {
		if _, err := work.ClaimTask(ctx, tx, "builder-1", &linkv1.ClaimTaskRequest{TaskId: &taskIDs[0]}); err != nil {
			return err
		}
		_, err := work.FinishTask(ctx, tx, "builder-1", &linkv1.FinishTaskRequest{
			TaskId: taskIDs[0], Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "The lexer is done.",
		})
		return err
	})
	write("The worker could not claim again", func(ctx context.Context, tx *store.Tx) error {
		_, err := work.ClaimTask(ctx, tx, "builder-1", &linkv1.ClaimTaskRequest{TaskId: &taskIDs[1]})
		return err
	})
	exec("Turn 2 could not begin", "INSERT INTO thread_items VALUES ('builder-1', 2, 2, 'user', transaction_timestamp())")

	lines := func(change agents.WorkerChange) string {
		t.Helper()
		var got string
		write("The task lines could not be read", func(ctx context.Context, tx *store.Tx) error {
			var err error
			got, err = noticeTaskLines(ctx, tx, change)
			return err
		})
		return got
	}
	turnEnded := func(turn int64) agents.WorkerChange {
		return agents.WorkerChange{Kind: agents.WorkerTurnEnded, WorkerID: "builder-1", LeadID: "lead-1", Turn: turn,
			Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED}
	}
	if got, want := lines(turnEnded(1)), "It finished task 1.1, Lexer: complete.\nIt still holds task 1.2, Parser, unfinished."; got != want {
		t.Errorf("The task lines of turn 1 are %q, want %q.", got, want)
	}
	if got, want := lines(turnEnded(2)), "It still holds task 1.2, Parser, unfinished."; got != want {
		t.Errorf("The task lines of turn 2 are %q, want %q.", got, want)
	}
	ended := agents.WorkerChange{Kind: agents.WorkerEnded, WorkerID: "builder-1", LeadID: "lead-1", Turn: 2, State: "stopped"}
	if got, want := lines(ended), "Its claim of task 1.2, Parser, stays with it."; got != want {
		t.Errorf("The task lines of an end are %q, want %q.", got, want)
	}
	if got := lines(agents.WorkerChange{Kind: agents.WorkerStalled, WorkerID: "builder-1", LeadID: "lead-1", Turn: 2}); got != "" {
		t.Errorf("A stalled worker's notice gained the lines %q, want none.", got)
	}

	// The lines follow the notice's first line, and the worker's answer stays after an empty line.
	if got, want := withTaskLines("Builder 1 (builder) finished its turn.\n\ndone", "It finished task 1.1, Lexer: complete."),
		"Builder 1 (builder) finished its turn.\nIt finished task 1.1, Lexer: complete.\n\ndone"; got != want {
		t.Errorf("The notice with its task line is %q, want %q.", got, want)
	}
	if got := withTaskLines("Builder 1 (builder) stopped.", ""); got != "Builder 1 (builder) stopped." {
		t.Errorf("A notice without task lines changed to %q.", got)
	}
}
