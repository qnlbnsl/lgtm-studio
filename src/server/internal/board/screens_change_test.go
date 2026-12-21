package board

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestSprintPlanningScreenDecision(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("Create the stand-in mockup revisions table", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
CREATE TABLE mockup_revisions (
    scope text NOT NULL, revision bigint NOT NULL, approved_at timestamptz,
    PRIMARY KEY (scope, revision)
)`)
		return err
	})
	plan := func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
		return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "First", Goal: "Ship the change."})
	}
	refusePlan := func(want string) {
		t.Helper()
		_, err := call(f, plan)
		var refusal *Refusal
		if !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET || refusal.Sentence != want {
			t.Fatalf("Planning returned %v, want %q.", err, want)
		}
	}
	const revision = 1
	decide := func(changes bool, note string) {
		t.Helper()
		written, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{ScreensChange: &changes})
		if err != nil || written.GetRevision() != revision {
			t.Fatalf("Recording the screen decision returned %v, %v.", written, err)
		}
		if !slices.Contains(f.told, lead+": "+note) {
			t.Fatalf("The lead's thread has no note %q.", note)
		}
	}
	agree := func() {
		t.Helper()
		f.write("Agree the end result", func(ctx context.Context, tx *store.Tx) error {
			return f.board.AgreeEndResult(ctx, tx, "p1", revision)
		})
	}
	const missing = "Record the answer to Screens change? before planning a sprint."
	const waiting = "Sprint planning waits for the owner's approval of the mockups."

	if _, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{ScreensChange: proto.Bool(false)}); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET) {
		t.Fatalf("Recording a decision for a draft returned %v.", err)
	}
	if _, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{{Text: "The owner sees the status."}}}); err != nil {
		t.Fatal(err)
	}
	agree()
	refusePlan(missing)
	decide(false, "No screen changes.")
	notes := len(f.told)
	decide(false, "No screen changes.")
	if len(f.told) != notes {
		t.Fatal("Repeating the same decision added another note.")
	}
	must(f, "Plan without mockups", plan)

	if _, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{ScreensChange: proto.Bool(true)}); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET) {
		t.Fatalf("Replacing the screen decision returned %v.", err)
	}
	f.write("Reopen the end result", func(ctx context.Context, tx *store.Tx) error {
		return f.board.reopenEndResult(ctx, tx, "p1")
	})
	refusePlan("Sprint planning waits for the owner's agreement of the end result.")
	agree()
	refusePlan(missing)

	recordMocks := func(revision int, approved bool) {
		t.Helper()
		f.write("Record mockups", func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `
INSERT INTO mockup_revisions (scope, revision, approved_at)
VALUES ('project:p1', $1, CASE WHEN $2 THEN transaction_timestamp() END)`, revision, approved)
			return err
		})
	}
	recordMocks(1, true)
	decide(true, "Screens change: mockups follow.")
	refusePlan(waiting)
	recordMocks(2, false)
	refusePlan(waiting)
	f.write("Approve the current mockups", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE mockup_revisions SET approved_at = transaction_timestamp() WHERE scope = 'project:p1' AND revision = 2")
		return err
	})
	must(f, "Plan with approved mockups", plan)
	recordMocks(3, false)
	refusePlan(waiting)

	older := proto.CloneOf(workflow.Shipped().Workflow)
	older.Settings.MockupApprovalBeforePlanning = false
	body, err := protojson.Marshal(older)
	if err != nil {
		t.Fatal(err)
	}
	file, _ := workflow.RepositoryFile("r1")
	path := filepath.Join(f.folder, file)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	sprint := must(f, "Plan with a workflow that omits the gate", plan)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	must(f, "Move a sprint with a kept workflow that omits the gate", func(ctx context.Context, tx *store.Tx) (*linkv1.MoveSprintResult, error) {
		return f.board.MoveSprint(ctx, tx, lead, &linkv1.MoveSprintRequest{SprintId: sprint.GetSprintId(), ToPhaseId: "build"})
	})
	f.write("Apply the owner's change of a stuck statement", func(ctx context.Context, tx *store.Tx) error {
		return f.board.DecideStatement(ctx, tx, "p1", 1, false, "The owner sees the latest status.")
	})
	refusePlan(missing)
}
