package testruns

import (
	"context"
	"errors"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"google.golang.org/protobuf/proto"
)

func TestBuildFinishRequiresPassedTree(t *testing.T) {
	f := newFixture(t, "test_pool_gate")
	if err := f.store.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		agents.Migrations(), board.Migrations(), workflow.Migrations(), Migrations()); err != nil {
		t.Fatal(err)
	}
	sprintID, taskID, workerID := newID(t), newID(t), newID(t)
	tree := strings.Repeat("a", 40)
	source := poolSource(t, f)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		sum, err := workflow.Keep(ctx, tx, workflow.Shipped())
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, start_id, run_id,
    active_turn, last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision, role, task, started_by_agent_id)
VALUES ($1, $2, $3, 'Builder', 'claude', 3, 'idle', $4, $5, NULL, 1, true, 1, 1, 1, 'builder', 'Build it.', $6)`,
			workerID, f.project, f.agentMachine, newID(t), newID(t), f.agent); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sprints
(id, project_id, repository_id, number, name, goal, priority, phase_id, lane, rank, depends_on, plan, workflow_sha256, last_task_number)
VALUES ($1, $2, $3, 1, 'Sprint', 'Build', 1, 'build', 1, 1, '{}', '', $4, 1)`, sprintID, f.project, f.repository, sum); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO tasks
(id, project_id, sprint_id, number, title, brief, kind, files, depends_on, done_when, points, complexity, state, holder_agent_id, added_by_owner)
VALUES ($1, $2, $3, 1, 'Build', 'Build it.', $4, '{}', '{}', '', 1, 1, 'claimed', $5, false)`,
			taskID, f.project, sprintID, int32(linkv1.TaskKind_TASK_KIND_BUILD), workerID)
		return err
	})
	b := board.New(f.store, nil, nil)
	req := &linkv1.FinishTaskRequest{TaskId: taskID, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
		Summary: "Built.", Commit: proto.String(strings.Repeat("b", 40)), TreeId: &tree}
	finish := func() error {
		var refused error
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := b.FinishTask(ctx, tx, workerID, req)
			var refusal *board.Refusal
			if errors.As(err, &refusal) {
				refused = err
				return nil
			}
			return err
		})
		return refused
	}
	var refusal *board.Refusal
	if err := finish(); !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED {
		t.Fatalf("Finishing without a passed run gave %v.", err)
	}
	lister := f.addMachine(t, "alpha", "linux", "amd64", true)
	source.WithChanges = true
	runID := startPoolLeg(t, f, source, lister, []string{"pkg TestA"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	finishPoolPart(t, f, lister, f.commands.take(lister)[0].GetRunTestPart(), 1500)
	if err := finish(); err != nil {
		t.Fatalf("Finishing with a passed run of the same tree gave %v.", err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var brief string
		err := tx.QueryRow(ctx, `SELECT brief FROM tasks WHERE subject_task_id = $1`, taskID).Scan(&brief)
		if err == nil && (!strings.Contains(brief, runID) || !strings.Contains(brief, "1.5s")) {
			t.Errorf("The review briefly reported %q.", brief)
		}
		return err
	})
}
