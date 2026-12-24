package board

import (
	"context"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func personalWorkflow(t *testing.T) *fixture {
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "workflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return fixtureOn(t, db, workflow.Migrations(), roles.Migrations(), Migrations())
}

func TestSQLiteBoardFixtureRemigration(t *testing.T) {
	f := personalWorkflow(t)
	if err := f.migrate(workflow.Migrations(), roles.Migrations(), Migrations()); err != nil {
		t.Fatal(err)
	}
}

func TestTaskDelivery(t *testing.T) {
	t.Parallel()
	t.Run("Personal", func(t *testing.T) {
		t.Parallel()
		testTaskDelivery(t, personalWorkflow(t))
	})
	t.Run("Connect", func(t *testing.T) {
		t.Parallel()
		testTaskDelivery(t, newFixture(t))
	})
}

func testTaskDelivery(t *testing.T, f *fixture) {
	f.write("add reviewer", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state) VALUES ('reviewer-1','p1','m1','Reviewer','reviewer','lead-1','codex','gpt','high','idle')`)
		return err
	})
	sprint := f.plan(lead, "Deliver")
	reqs := f.add(sprint.SprintId, build("One", nil), build("Two", nil), build("Both", nil, "#1", "#2"))
	var actions []string
	f.board.SetWake(func(ctx context.Context, tx *store.Tx, _, who, _, post, _ string) (bool, error) {
		pending, err := PendingDelivery(ctx, tx, post, who)
		if err != nil || !pending || who != lead {
			t.Fatalf("wrong action for %s, pending %v, error %v", who, pending, err)
		}
		actions = append(actions, post)
		return true, nil
	})
	assertExpired := func(id string) {
		t.Helper()
		f.write("check delayed action", func(ctx context.Context, tx *store.Tx) error {
			if ok, err := PendingDelivery(ctx, tx, id, lead); err != nil || ok {
				t.Fatalf("obsolete post %s remains deliverable, err %v", id, err)
			}
			return nil
		})
	}
	for i, worker := range []string{builder1, "builder-2"} {
		id := reqs[i].TaskId
		if _, err := f.claim(worker, &id); err != nil {
			t.Fatal(err)
		}
		f.finish(worker, &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Ready."})
		if len(actions) != i+1 {
			t.Fatalf("expected one request to assign the review, got %v", actions)
		}
		f.passReview(id)
		assertExpired(actions[i])
	}
	if len(actions) != 3 {
		t.Fatalf("only the last pass should release the dependent, got %v", actions)
	}
	id := reqs[2].TaskId
	if _, err := f.claim(builder1, &id); err != nil {
		t.Fatal(err)
	}
	assertExpired(actions[2])
	req := &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_BLOCKED, Summary: "Need help."}
	f.finish(builder1, req)
	if _, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
		return f.board.FinishTask(ctx, tx, builder1, req)
	}); err == nil || len(actions) != 4 {
		t.Fatal("duplicate blocker started a second action", err)
	}
	f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_HANDOFF, Summary: "Reassign."})
	if len(actions) != 5 {
		t.Fatal("missed handoff")
	}
	assertExpired(actions[3])
	if _, err := f.claim(builder1, &id); err != nil {
		t.Fatal(err)
	}
	assertExpired(actions[4])
	f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Ready."})
	f.passReview(id)
	if len(actions) != 7 {
		t.Fatal("expected the review and one final handoff", actions)
	}
	assertExpired(actions[2])
}

func TestAssignmentExpiresOnRelease(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		fixture func(*testing.T) *fixture
	}{{"Personal", personalWorkflow}, {"Connect", newFixture}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := tc.fixture(t)
			sprint := f.plan(lead, "Assigned")
			id := f.add(sprint.SprintId, build("One", nil))[0].TaskId
			var prior string
			for range 2 {
				f.write("assign", func(ctx context.Context, tx *store.Tx) error {
					assigned, err := f.board.AssignTask(ctx, tx, lead, &linkv1.AssignTaskRequest{WorkerId: builder1, TaskId: id})
					if err != nil {
						return err
					}
					result, err := f.board.AssignmentPost(ctx, tx, lead, &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_HANDOFF, TaskId: &id, ToAgentIds: []string{builder1}, ActionRequired: true, Text: assigned.Brief})
					if err != nil {
						return err
					}
					if ok, err := PendingDelivery(ctx, tx, result.PostId, builder1); err != nil || !ok {
						t.Fatal("Current assignment unreachable", err)
					}
					if prior != "" {
						if ok, err := PendingDelivery(ctx, tx, prior, builder1); err != nil || ok {
							t.Fatal("Old assignment reactivated", err)
						}
					}
					prior = result.PostId
					return nil
				})
				f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_HANDOFF, Summary: "Reassign."})
			}
		})
	}
}
