package teams

import (
	"context"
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

// A submitted task needs a reviewer. Recovery of the next claim belongs to the sweep.
func TestTaskHandoffAndRecovery(t *testing.T) {
	t.Parallel()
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
CREATE TABLE import_discovery(worker_id text,state text,project_id text,detail text NOT NULL DEFAULT '');
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL, lead_agent_id text NOT NULL,
    deleted boolean NOT NULL DEFAULT false, import_request_id text, kind text);
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL, name text NOT NULL,
    role text NOT NULL, started_by_agent_id text, harness text NOT NULL, model_id text, effort_id text, state text NOT NULL, resume_mark text, sign_in_renewal text, finished_start text);
CREATE TABLE project_pauses(project_id text,team_id text,paused_at timestamptz,by_agent_id text);
CREATE TABLE thread_items (agent_id text NOT NULL, number bigint NOT NULL, turn bigint NOT NULL, kind text NOT NULL,
    began_at timestamptz NOT NULL, PRIMARY KEY (agent_id, number));
INSERT INTO projects VALUES ('p1', 'r1', 'm1', 'lead-1');
INSERT INTO agents VALUES
    ('lead-1', 'p1', 'm1', 'Project lead', 'lead', NULL, 'claude', 'opus', 'high', 'working'),
    ('builder-1', 'p1', 'm1', 'Builder 1', 'builder', 'lead-1', 'claude', 'sonnet', 'medium', 'working')`)
	if err := db.Migrate(t.Context(), workflow.Migrations(), roles.Migrations(), board.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}
	work := board.New(db, nil, workflow.NewService(db))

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
	var woke []string
	work.SetWake(func(_ context.Context, _ *store.Tx, _, lead, _, post, _ string) (bool, error) {
		if lead != "lead-1" || post == "" {
			t.Fatal("Handoff lost its target or post")
		}
		woke = append(woke, post)
		return true, nil
	})
	// Turn 1 begins, and in it the worker finishes task 1.1 and claims task 1.2.
	exec("Turn 1 could not begin", "INSERT INTO thread_items VALUES ('builder-1', 1, 1, 'user', transaction_timestamp())")
	write("The worker could not work", func(ctx context.Context, tx *store.Tx) error {
		if _, err := work.ClaimTask(ctx, tx, "builder-1", &linkv1.ClaimTaskRequest{TaskId: &taskIDs[0]}); err != nil {
			return err
		}
		_, err := work.FinishTask(ctx, tx, "builder-1", &linkv1.FinishTaskRequest{
			TaskId: taskIDs[0], Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "The lexer is done.", Commit: proto.String(strings.Repeat("a", 40)), TreeId: proto.String(strings.Repeat("c", 40)),
		})
		return err
	})
	write("The worker could not claim again", func(ctx context.Context, tx *store.Tx) error {
		_, err := work.ClaimTask(ctx, tx, "builder-1", &linkv1.ClaimTaskRequest{TaskId: &taskIDs[1]})
		return err
	})
	exec("Turn 2 could not begin", "INSERT INTO thread_items VALUES ('builder-1', 2, 2, 'user', transaction_timestamp())")

	if len(woke) != 1 {
		t.Fatalf("Review handoffs %v", woke)
	}
	n := Notices{importBoard: work}
	for _, kind := range []agents.WorkerChangeKind{agents.WorkerTurnEnded, agents.WorkerEnded, agents.WorkerEnded} {
		write("Recovery", func(ctx context.Context, tx *store.Tx) error {
			return n.WorkerChanged(ctx, tx, agents.WorkerChange{Kind: kind, WorkerID: "builder-1", LeadID: "lead-1", Turn: 2, State: "failed", Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FAILED})
		})
	}
	if len(woke) != 1 {
		t.Fatalf("A claimed task woke the lead before the sweep could remind or replace its holder: %v", woke)
	}
	// An unrelated failure without a claim still needs its original notice.
	exec("Release the claim", "UPDATE tasks SET state='queued',holder_agent_id=NULL WHERE holder_agent_id='builder-1'")
	for range 2 {
		write("Recovery without a claim", func(ctx context.Context, tx *store.Tx) error {
			return n.WorkerChanged(ctx, tx, agents.WorkerChange{Kind: agents.WorkerEnded, WorkerID: "builder-1", LeadID: "lead-1", Turn: 3, State: "failed"})
		})
	}
	if len(woke) != 2 {
		t.Fatalf("Expected one recovery for the unassigned worker, got %v", woke)
	}
}
