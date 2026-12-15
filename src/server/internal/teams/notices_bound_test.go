package teams

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The review of the Board and Teams parts found that the notice of a finished turn grew with every
// task that the worker finished in the turn. A notice above the bytes of a message failed the report
// of the turn, and the machine's event stream stopped at it. The notice of a turn in which a worker
// finished 110 tasks with the longest titles still fits a message, names as many tasks as fit, counts
// the rest, names the task that the worker holds, and keeps the worker's answer whole.
func TestNoticeOfManyFinishedTasksFitsAMessage(t *testing.T) {
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "teams_notice_bound"), store.ConnectionPolicy{})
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
CREATE TABLE repository_folders (id text PRIMARY KEY, machine_id text NOT NULL, resolved_path text NOT NULL);
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL, lead_agent_id text NOT NULL,
    folder_id text NOT NULL, deleted boolean NOT NULL DEFAULT false, import_request_id text);
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL, name text NOT NULL,
    role text NOT NULL, started_by_agent_id text, harness text NOT NULL, model_id text, effort_id text, state text NOT NULL,
    start_id text, active_turn bigint, failure_reason text, branch text, worktree_path text, last_answer_turn bigint, checkout_folder_id text);
CREATE TABLE thread_items (agent_id text NOT NULL, number bigint NOT NULL, turn bigint NOT NULL, kind text NOT NULL,
    began_at timestamptz NOT NULL, text text NOT NULL DEFAULT '', PRIMARY KEY (agent_id, number));
INSERT INTO repository_folders VALUES ('f1', 'm1', '/work/sample');
INSERT INTO projects VALUES ('p1', 'r1', 'm1', 'lead-1', 'f1');
INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state) VALUES
    ('lead-1', 'p1', 'm1', 'Project lead', 'lead', NULL, 'claude', 'opus', 'high', 'working'),
    ('builder-1', 'p1', 'm1', 'Builder 1', 'builder', 'lead-1', 'claude', 'sonnet', 'medium', 'working')`)
	if err := db.Migrate(t.Context(), workflow.Migrations(), board.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}
	work := board.New(db, nil, workflow.NewService(db, workflow.New("", nil)))

	// Seven calls of 16 tasks each add 112 tasks, each with a title of 256 bytes.
	const tasks, finished = 112, 110
	var taskIDs []string
	write("The lead could not plan", func(ctx context.Context, tx *store.Tx) error {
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
		sprint, err := work.PlanSprint(ctx, tx, "lead-1", &linkv1.PlanSprintRequest{Name: "Many", Goal: "Many small tasks."})
		if err != nil {
			return err
		}
		for first := 0; first < tasks; first += 16 {
			var specs []*linkv1.TaskSpec
			for i := first; i < first+16; i++ {
				title := fmt.Sprintf("Task %03d ", i+1)
				title += strings.Repeat("t", 256-len(title))
				specs = append(specs, &linkv1.TaskSpec{Title: title, Brief: "Do it.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM})
			}
			added, err := work.AddTasks(ctx, tx, "lead-1", &linkv1.AddTasksRequest{SprintId: sprint.GetSprintId(), Tasks: specs})
			if err != nil {
				return err
			}
			for _, task := range added.GetTasks() {
				taskIDs = append(taskIDs, task.GetTaskId())
			}
		}
		return nil
	})

	// In turn 1 the worker finishes 110 tasks, one call each, claims the next one, and answers with
	// more than the bytes of an answer that a notice carries.
	exec("Turn 1 could not begin", "INSERT INTO thread_items VALUES ('builder-1', 1, 1, 'user', transaction_timestamp())")
	write("The worker could not work", func(ctx context.Context, tx *store.Tx) error {
		for _, id := range taskIDs[:finished] {
			if _, err := work.ClaimTask(ctx, tx, "builder-1", &linkv1.ClaimTaskRequest{TaskId: &id}); err != nil {
				return err
			}
			if _, err := work.FinishTask(ctx, tx, "builder-1", &linkv1.FinishTaskRequest{
				TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Done.",
			}); err != nil {
				return err
			}
		}
		_, err := work.ClaimTask(ctx, tx, "builder-1", &linkv1.ClaimTaskRequest{TaskId: &taskIDs[finished]})
		return err
	})
	exec("The answer could not be stored", `
INSERT INTO thread_items VALUES ('builder-1', 2, 1, 'agent', transaction_timestamp(), repeat('a', 5000));
UPDATE agents SET last_answer_turn = 1 WHERE id = 'builder-1'`)

	sender := &fakeSender{}
	notices := &Notices{sender: sender, stall: sender}
	write("The notice of the turn failed", func(ctx context.Context, tx *store.Tx) error {
		return notices.WorkerChanged(ctx, tx, agents.WorkerChange{Kind: agents.WorkerTurnEnded, MachineID: "m1",
			WorkerID: "builder-1", LeadID: "lead-1", Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED})
	})
	if len(sender.sent) != 1 {
		t.Fatalf("The lead received %d notices, want 1.", len(sender.sent))
	}
	text := sender.sent[0].text
	if len(text) > noticeBytes || !utf8.ValidString(text) {
		t.Fatalf("The notice holds %d bytes, more than the %d bytes of a message.", len(text), noticeBytes)
	}
	if want := "Builder 1 (builder) finished its turn. Its answer is cut after 4 kibibytes.\nIt finished task 1.1, Task 001 "; !strings.HasPrefix(text, want) {
		t.Errorf("The notice begins %q, want %q.", text[:min(len(text), 160)], want)
	}
	named := strings.Count(text, "It finished task ")
	if named == 0 || named >= finished {
		t.Fatalf("The notice names %d finished tasks, want some but fewer than %d.", named, finished)
	}
	if count := "\nIt finished " + strconv.Itoa(finished-named) + " more tasks in this turn, which this notice does not name.\n"; !strings.Contains(text, count) {
		t.Errorf("The notice lacks the line %q that counts the tasks it does not name.", count)
	}
	if held := "\nIt still holds task 1." + strconv.Itoa(finished+1) + ", Task " + strconv.Itoa(finished+1) + " "; !strings.Contains(text, held) {
		t.Errorf("The notice lacks the task that the worker holds, %q.", held)
	}
	if !strings.HasSuffix(text, ", unfinished.\n\n"+strings.Repeat("a", noticeAnswerBytes)) {
		t.Error("The worker's answer does not follow the task lines whole.")
	}
}
