package teams

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// A long turn retains task history without forwarding a final.
func TestFinishedTasksRemainSilentAndExplorerHandsOffOnce(t *testing.T) {
	t.Parallel()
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
CREATE TABLE import_discovery(worker_id text,state text,project_id text,detail text NOT NULL DEFAULT '');
CREATE TABLE repository_folders (id text PRIMARY KEY, machine_id text NOT NULL, resolved_path text NOT NULL);
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL, lead_agent_id text NOT NULL,
    folder_id text NOT NULL, deleted boolean NOT NULL DEFAULT false, import_request_id text, kind text);
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL, name text NOT NULL,
    role text NOT NULL, started_by_agent_id text, harness text NOT NULL, model_id text, effort_id text, state text NOT NULL,
    start_id text, active_turn bigint, failure_reason text, branch text, worktree_path text, last_answer_turn bigint, checkout_folder_id text, resume_mark text, sign_in_renewal text, finished_start text);
CREATE TABLE project_pauses(project_id text,team_id text,paused_at timestamptz,by_agent_id text);
CREATE TABLE thread_items (agent_id text NOT NULL, number bigint NOT NULL, turn bigint NOT NULL, kind text NOT NULL,
    began_at timestamptz NOT NULL, text text NOT NULL DEFAULT '', PRIMARY KEY (agent_id, number));
INSERT INTO repository_folders VALUES ('f1', 'm1', '/work/sample');
INSERT INTO projects VALUES ('p1', 'r1', 'm1', 'lead-1', 'f1');
INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state) VALUES
    ('lead-1', 'p1', 'm1', 'Project lead', 'lead', NULL, 'claude', 'opus', 'high', 'working'),
    ('builder-1', 'p1', 'm1', 'Builder 1', 'builder', 'lead-1', 'claude', 'sonnet', 'medium', 'working')`)
	if err := db.Migrate(t.Context(), workflow.Migrations(), roles.Migrations(), board.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}
	work := board.New(db, nil, workflow.NewService(db))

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

	// In turn 1 the worker finishes 110 tasks, one call each, claims the next one, and gives a long final.
	exec("Turn 1 could not begin", "INSERT INTO thread_items VALUES ('builder-1', 1, 1, 'user', transaction_timestamp())")
	for _, id := range taskIDs[:finished] {
		write("The worker could not work", func(ctx context.Context, tx *store.Tx) error {
			if _, err := work.ClaimTask(ctx, tx, "builder-1", &linkv1.ClaimTaskRequest{TaskId: &id}); err != nil {
				return err
			}
			if _, err := work.FinishTask(ctx, tx, "builder-1", &linkv1.FinishTaskRequest{
				TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Done.", Commit: proto.String(strings.Repeat("a", 40)), TreeId: proto.String(strings.Repeat("c", 40)),
			}); err != nil {
				return err
			}
			return nil
		})
	}
	write("The worker could not claim", func(ctx context.Context, tx *store.Tx) error {
		_, err := work.ClaimTask(ctx, tx, "builder-1", &linkv1.ClaimTaskRequest{TaskId: &taskIDs[finished]})
		return err
	})
	exec("The answer could not be stored", `
INSERT INTO thread_items VALUES ('builder-1', 2, 1, 'agent', transaction_timestamp(), repeat('a', 5000));
UPDATE agents SET last_answer_turn = 1 WHERE id = 'builder-1'`)

	notices := &Notices{importBoard: work}
	work.SetWake(func(context.Context, *store.Tx, string, string, string, string, string) (bool, error) {
		t.Fatal("Turn completion woke a lead")
		return false, nil
	})
	write("The notice of the turn failed", func(ctx context.Context, tx *store.Tx) error {
		return notices.WorkerChanged(ctx, tx, agents.WorkerChange{Kind: agents.WorkerTurnEnded, MachineID: "m1",
			WorkerID: "builder-1", LeadID: "lead-1", Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED})
	})

	// The explorer ended with a text answer. Studio must hand off the saved report exactly
	// once, including when a second observer replays the completion.
	exec("The discovery could not be started", `
INSERT INTO agents (id,project_id,machine_id,name,role,started_by_agent_id,harness,state,last_answer_turn)
VALUES ('explorer','p1','m1','Explorer','explorer','lead-1','claude','working',1);
INSERT INTO import_discovery VALUES ('explorer','working','p1');
INSERT INTO thread_items VALUES ('explorer',1,1,'agent',transaction_timestamp(),'Private report body')`)
	wakes := 0
	work.SetWake(func(ctx context.Context, tx *store.Tx, machine, recipient, author, post, text string) (bool, error) {
		wakes++
		ok, err := board.PendingDelivery(ctx, tx, post, recipient)
		if err != nil || !ok || machine != "m1" || recipient != "lead-1" || author != "explorer" || strings.Contains(text, "Private report body") || !strings.Contains(text, "read_worker") {
			t.Fatalf("Unexpected discovery delivery %q, %q, %q, %q, %v", machine, recipient, author, text, err)
		}
		return true, nil
	})
	for range 2 {
		write("Explorer completion", func(ctx context.Context, tx *store.Tx) error {
			return notices.WorkerChanged(ctx, tx, agents.WorkerChange{Kind: agents.WorkerTurnEnded, MachineID: "m1", WorkerID: "explorer", LeadID: "lead-1", Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED})
		})
	}
	if wakes != 1 {
		t.Fatalf("Got %d handoffs", wakes)
	}
}
