package reviews

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func newPolicyFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.write("Prepare the model policy tables", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
CREATE TABLE repositories (id text PRIMARY KEY);
INSERT INTO repositories VALUES ('r1');
CREATE TABLE service_settings (id integer PRIMARY KEY, revision bigint NOT NULL);
INSERT INTO service_settings VALUES (1, 1);
ALTER TABLE agents ADD COLUMN owner_harness_default boolean NOT NULL DEFAULT false`)
		return err
	})
	if err := f.db.Migrate(t.Context(), workflow.Migrations(), board.Migrations(), modelpolicy.Migrations()); err != nil {
		t.Fatal(err)
	}
	f.work.SetModelPolicy(modelpolicy.New(modelpolicy.Options{Store: f.db}))
	return f
}

func (f *fixture) roundAuthor(opened *linkv1.StartReviewRoundResult) *string {
	f.t.Helper()
	var author *string
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT author_assignment_id FROM review_rounds WHERE series_id=$1 AND number=$2",
			opened.SeriesId, opened.Round).Scan(&author)
	}); err != nil {
		f.t.Fatal(err)
	}
	return author
}

func (f *fixture) roundTask(sprint string) (*linkv1.AddTasksResult, error) {
	f.t.Helper()
	return call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.AddTasksResult, error) {
		return f.work.AddTasks(ctx, tx, lead, &linkv1.AddTasksRequest{SprintId: sprint, Tasks: []*linkv1.TaskSpec{{
			Title: "Review the sprint", Brief: "Verify the sprint.", Kind: linkv1.TaskKind_TASK_KIND_REVIEW,
			WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM,
			ComplexityReason: "Check one sprint through one review lens.",
		}}})
	})
}

func TestOwnerHarnessDefaultRoundsHaveNoReviewerAuthority(t *testing.T) {
	f := newPolicyFixture(t)
	f.write("Use the owner's harness default", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET owner_harness_default=true, model_id=NULL, effort_id=NULL WHERE id=$1", lead)
		return err
	})
	sprint := f.plan()
	// The stored flag alone must not let a second caller act as this project's lead.
	f.write("Add a different lead", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, role, harness, state, owner_harness_default)
VALUES ('other-lead', 'p1', 'm1', 'Other lead', 'lead', 'claude', 'working', true)`)
		return err
	})
	if _, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.StartReviewRoundResult, error) {
		return f.reviews.StartRound(ctx, tx, "other-lead", &linkv1.StartReviewRoundRequest{SprintId: sprint, Kind: planK})
	}); !errors.Is(err, modelpolicy.ErrAssignment) {
		t.Fatalf("A different lead tried to use the manual exception and got %v.", err)
	}
	for _, kind := range []linkv1.ReviewSeriesKind{planK, prodK} {
		if kind == prodK {
			for _, phase := range []string{"build", "verify", "review"} {
				if err := f.moveSprint(sprint, phase); err != nil {
					t.Fatal(err)
				}
			}
		}
		opened := f.start(sprint, kind)
		if f.roundAuthor(opened) != nil {
			t.Fatal("The manual round acquired an author assignment.")
		}
		_, err := f.roundTask(sprint)
		var refusal *board.Refusal
		if !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST {
			t.Fatalf("Adding a reviewer without a saved author returned %v.", err)
		}
		if kind == prodK {
			refused(f, "Leave review with an open product round", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET,
				func(ctx context.Context, tx *store.Tx) (*linkv1.MoveSprintResult, error) {
					return f.work.MoveSprint(ctx, tx, lead, &linkv1.MoveSprintRequest{SprintId: sprint, ToPhaseId: "handover"})
				})
		}
		refused(f, "Close an empty round", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE,
			func(ctx context.Context, tx *store.Tx) (*linkv1.CloseReviewRoundResult, error) {
				return f.reviews.CloseRound(ctx, tx, lead, &linkv1.CloseReviewRoundRequest{SeriesId: opened.SeriesId, Round: opened.Round})
			})
	}
	if err := f.moveSprint(sprint, "handover"); err == nil {
		t.Fatal("An empty round allowed handover.")
	}
}

func TestGovernedRoundRequiresActiveAssignment(t *testing.T) {
	f := newPolicyFixture(t)
	sprint := f.plan()
	requireRefusal := func() {
		t.Helper()
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.StartReviewRoundResult, error) {
			return f.reviews.StartRound(ctx, tx, lead, &linkv1.StartReviewRoundRequest{SprintId: sprint, Kind: planK})
		})
		if !errors.Is(err, modelpolicy.ErrAssignment) {
			t.Fatalf("Opening a governed round without an active assignment returned %v.", err)
		}
	}
	requireRefusal()
	resolution, err := proto.Marshal(&webv1.ModelResolution{Id: "resolution", AssignmentId: "assignment"})
	if err != nil {
		t.Fatal(err)
	}
	f.write("Save a blocked lead assignment", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO model_policy_resolutions(id,launch_id,attempt_id,request,resolution)
VALUES('resolution','launch','attempt','',$1)`, resolution); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO model_policy_assignments(id,agent_id,start_id,resolution_id,resolution,request,state)
VALUES('assignment',$1,'start','resolution',$2,'','blocked')`, lead, resolution)
		return err
	})
	requireRefusal()
	// A conflicting flag must not turn blocked work into a manual review.
	f.write("Set the owner flag on the blocked lead", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET owner_harness_default=true WHERE id=$1", lead)
		return err
	})
	requireRefusal()
	f.write("Check an incomplete active binding", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
UPDATE agents SET owner_harness_default=false WHERE id='lead-1';
UPDATE model_policy_assignments SET state='active', resolution='' WHERE id='assignment'`)
		return err
	})
	requireRefusal()
	f.write("Activate the lead assignment", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE model_policy_assignments SET resolution=$2 WHERE agent_id=$1", lead, resolution)
		return err
	})
	opened := f.start(sprint, planK)
	if author := f.roundAuthor(opened); author == nil || *author != "assignment" || opened.Round != 1 {
		t.Fatal("The first governed round did not keep the active assignment.")
	}
	if _, err := f.roundTask(sprint); err != nil {
		t.Fatalf("Adding a review task with the saved author failed: %v", err)
	}
}
