package board

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// leaveDefine agrees the end result of the caller's project while the project is in 1 Define, so
// that its lead may plan sprints. The fixture's plan helper calls it.
func (f *fixture) leaveDefine(callerID string) {
	f.t.Helper()
	f.write("The project could not leave 1 Define", func(ctx context.Context, tx *store.Tx) error {
		var projectID string
		if err := tx.QueryRow(ctx, "SELECT project_id FROM agents WHERE id = $1", callerID).Scan(&projectID); err != nil {
			return err
		}
		stage, found, err := readStage(ctx, tx, projectID)
		if err != nil {
			return err
		}
		if !found || !stage.Agreed {
			if err := f.board.AgreeEndResult(ctx, tx, projectID, 0); err != nil {
				return err
			}
		}
		return f.recordNoScreenChanges(ctx, tx, projectID)
	})
}

func (f *fixture) recordNoScreenChanges(ctx context.Context, tx *store.Tx, projectID string) error {
	var leadID string
	if err := tx.QueryRow(ctx, "SELECT lead_agent_id FROM projects WHERE id = $1", projectID).Scan(&leadID); err != nil {
		return err
	}
	_, err := f.board.WriteEndResult(ctx, tx, leadID, &linkv1.WriteEndResultRequest{ScreensChange: new(bool)})
	return err
}

func (f *fixture) writeEndResult(callerID string, req *linkv1.WriteEndResultRequest) (*linkv1.WriteEndResultResult, error) {
	f.t.Helper()
	return call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.WriteEndResultResult, error) {
		return f.board.WriteEndResult(ctx, tx, callerID, req)
	})
}

func (f *fixture) stage(projectID string) *webv1.ProjectStage {
	f.t.Helper()
	var stage *webv1.ProjectStage
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		stage, _, err = loadStage(ctx, tx, projectID)
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return stage
}

func (f *fixture) ownerEndResult(what string, run func(context.Context, *store.Tx) (string, error)) error {
	f.t.Helper()
	_, err := call(f, run)
	return err
}

func numbered(number uint32, text string) *linkv1.StatementSpec {
	return &linkv1.StatementSpec{Number: &number, Text: text}
}

// LB3 on the server: plan_sprint is refused in 1 Define. The project lead writes three
// statements, changes one and removes one, and each change keeps the earlier wording. The owner
// agrees the newest revision only, which moves the project to 2 Design and teams, and the lead's
// next write is refused. Reopen makes the end result a draft again. A sprint names the statements
// that it delivers.
func TestEndResult(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	refused(f, "plan_sprint in 1 Define", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_PROJECT_IN_DEFINE,
		func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
			return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Early", Goal: "Too early."})
		})
	if _, err := f.writeEndResult(builder1, &linkv1.WriteEndResultRequest{}); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD) {
		t.Errorf("A builder's write_end_result returned %v, want \"not the project lead\".", err)
	}

	next := "Plan the first sprint."
	written, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{
		Statements: []*linkv1.StatementSpec{
			{Text: "The owner plans a sprint on the Board."},
			{Text: "A worker claims a task."},
			{Text: "No mobile application.", Exclusion: true},
		},
		NextSteps: &next,
	})
	if err != nil || written.GetRevision() != 1 || !slices.Equal(written.GetNumbers(), []uint32{1, 2, 3}) {
		t.Fatalf("The first write returned %v (%v), want revision 1 with statements 1 to 3.", written, err)
	}
	if _, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{numbered(9, "No such.")}}); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST) {
		t.Errorf("A change of statement 9 returned %v, want \"invalid request\".", err)
	}
	written, err = f.writeEndResult(lead, &linkv1.WriteEndResultRequest{
		Statements:    []*linkv1.StatementSpec{numbered(2, "A worker claims the oldest ready task."), {Text: "The owner follows the work."}},
		RemoveNumbers: []uint32{3},
	})
	if err != nil || written.GetRevision() != 2 || !slices.Equal(written.GetNumbers(), []uint32{1, 2, 4}) {
		t.Fatalf("The second write returned %v (%v), want revision 2 with statements 1, 2 and 4.", written, err)
	}

	result := f.stage("p1").GetEndResult()
	if result.GetGoal() != "The goal of the project." || result.GetRevision() != 2 || result.GetAgreed() || result.AgreedRevision != nil ||
		result.GetNextSteps() != next || len(result.GetStatements()) != 4 {
		t.Fatalf("The draft end result is %v.", result)
	}
	two, three := result.GetStatements()[1], result.GetStatements()[2]
	if two.GetNumber() != 2 || two.GetText() != "A worker claims the oldest ready task." || len(two.GetEarlier()) != 1 ||
		two.GetEarlier()[0].GetRevision() != 1 || two.GetEarlier()[0].GetText() != "A worker claims a task." || two.GetEarlier()[0].GetUntil() == nil {
		t.Errorf("Statement 2 is %v, want the new text with the earlier wording of revision 1.", two)
	}
	if three.GetNumber() != 3 || !three.GetRemoved() || !three.GetExclusion() {
		t.Errorf("Statement 3 is %v, want a removed exclusion.", three)
	}
	// Each project has its stage from the write that created it (issue 1894), so the watch of
	// every project's stage lists p2 too, in its first phase without an end result.
	stages, err := listStagesFor(t, f, "")
	if err != nil || len(stages) != 2 || stages[0].GetId() != "p1" || stages[1].GetId() != "p2" ||
		stages[1].GetPhaseId() != "define" || stages[1].GetEndResult().GetRevision() != 0 {
		t.Errorf("The watch of every project's stage lists %v (%v).", stages, err)
	}

	// The owner agrees the newest revision only.
	var refusal ownerError
	err = f.ownerEndResult("agree", func(ctx context.Context, tx *store.Tx) (string, error) {
		return "p1", f.board.AgreeEndResult(ctx, tx, "p1", 1)
	})
	if !errors.As(err, &refusal) || refusal.code != connect.CodeFailedPrecondition {
		t.Errorf("Agreeing revision 1 of 2 returned %v, want failed_precondition.", err)
	}
	f.told = nil
	if err := f.ownerEndResult("agree", func(ctx context.Context, tx *store.Tx) (string, error) {
		return "p1", f.board.AgreeEndResult(ctx, tx, "p1", 2)
	}); err != nil {
		t.Fatalf("Agreeing revision 2 failed: %v", err)
	}
	stage := f.stage("p1")
	if stage.GetPhaseId() != "design" || !stage.GetEndResult().GetAgreed() || stage.GetEndResult().GetAgreedRevision() != 2 ||
		stage.GetEndResult().GetAgreedAt() == nil {
		t.Errorf("After the agreement the stage is %v.", stage)
	}
	if told := f.lastTold(); !strings.Contains(told, "The owner agreed revision 2 of the end result") ||
		!strings.Contains(told, "2 Design and teams") {
		t.Errorf("The lead was told on the agreement:\n%s", told)
	}
	if _, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{{Text: "Late."}}}); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_END_RESULT_AGREED) {
		t.Errorf("A write after the agreement returned %v, want \"end result agreed\".", err)
	}

	// A sprint names the statements that it delivers, which must be statements of the end result.
	f.write("Record that the approved end result changes no screens", func(ctx context.Context, tx *store.Tx) error {
		return f.recordNoScreenChanges(ctx, tx, "p1")
	})
	refused(f, "A sprint that names statement 7", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
			return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Board", Goal: "The Board.", Statements: []uint32{1, 7}})
		})
	sprint := must(f, "plan_sprint with statements", func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
		return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Board", Goal: "The Board.", Statements: []uint32{2, 1}})
	}).GetSprintId()
	if got := f.sprint("p1", sprint).GetStatements(); !slices.Equal(got, []uint32{2, 1}) {
		t.Errorf("The sprint delivers %v, want statements 2 and 1.", got)
	}
	must(f, "update_sprint with statements", func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateSprintResult, error) {
		return f.board.UpdateSprint(ctx, tx, lead, &linkv1.UpdateSprintRequest{SprintId: sprint, Statements: &linkv1.StatementNumbers{Numbers: []uint32{4}}})
	})
	if got := f.sprint("p1", sprint).GetStatements(); !slices.Equal(got, []uint32{4}) {
		t.Errorf("After update_sprint the sprint delivers %v, want statement 4.", got)
	}

	// Reopen makes the end result a draft again, without a move of the project.
	reopen := func() error {
		return f.ownerEndResult("reopen", func(ctx context.Context, tx *store.Tx) (string, error) {
			return "p1", f.board.reopenEndResult(ctx, tx, "p1")
		})
	}
	if err := reopen(); err != nil {
		t.Fatalf("Reopen failed: %v", err)
	}
	if err := reopen(); !errors.As(err, &refusal) || refusal.code != connect.CodeFailedPrecondition {
		t.Errorf("Reopening a draft returned %v, want failed_precondition.", err)
	}
	stage = f.stage("p1")
	if stage.GetPhaseId() != "design" || stage.GetEndResult().GetAgreed() || stage.GetEndResult().AgreedRevision != nil {
		t.Errorf("After reopen the stage is %v.", stage)
	}
	if written, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{numbered(1, "The lead plans a sprint on the Board.")}}); err != nil || written.GetRevision() != 3 {
		t.Errorf("The write after reopen returned %v (%v), want revision 3.", written, err)
	}
}

func listStagesFor(t *testing.T, f *fixture, projectID string) ([]*webv1.ProjectStage, error) {
	t.Helper()
	var stages []*webv1.ProjectStage
	err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		stages, err = listStages(ctx, tx, projectID)
		return err
	})
	return stages, err
}
