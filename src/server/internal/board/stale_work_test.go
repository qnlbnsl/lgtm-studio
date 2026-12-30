package board

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// A later finish can still belong to an earlier assignment.
// Change E1 through the board before completion, with agent review disabled.
func TestStaleWorkCannotSatisfyNewWording(t *testing.T) {
	for _, when := range []string{"Unchanged", "WhileQueued", "AfterClaim", "AfterFinish", "AfterHandover"} {
		t.Run(when, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.board.SetProjectValues(func(context.Context, *store.Tx, string) (*webv1.ProjectSettings, error) {
				return &webv1.ProjectSettings{AgentReview: proto.Bool(false)}, nil
			})
			written, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{
				{Text: "Index every report."}, {Text: "Exclude exports.", Exclusion: true},
			}})
			if err != nil {
				t.Fatal(err)
			}
			f.write("Agree to the statements", func(ctx context.Context, tx *store.Tx) error {
				return f.board.AgreeEndResult(ctx, tx, "p1", written.GetRevision())
			})
			f.leaveDefine(lead)
			move := func(to string) error {
				_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.MoveProjectResult, error) {
					return f.board.MoveProject(ctx, tx, lead, &linkv1.MoveProjectRequest{ToPhaseId: to})
				})
				return err
			}
			id := must(f, "Plan the sprint", func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
				return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Reports", Goal: "Index reports.", Statements: []uint32{1}})
			}).GetSprintId()
			if reason := gateRefusal(move("running")); !strings.Contains(reason, "sprint 1") {
				t.Fatalf("An unfinished sprint returned %q.", reason)
			}
			spec := build("index", []string{"index.go"})
			spec.Kind = linkv1.TaskKind_TASK_KIND_OTHER
			task := f.add(id, spec)[0].GetTaskId()
			revise := func() {
				f.write("Reopen", func(ctx context.Context, tx *store.Tx) error {
					return f.board.reopenEndResult(ctx, tx, "p1")
				})
				second, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{
					numbered(1, "Index every report and show the author in search results."),
				}})
				if err != nil || second.GetRevision() != 2 {
					t.Fatalf("Expected revision 2, got %v (%v)", second, err)
				}
				f.write("Agree to revision 2", func(ctx context.Context, tx *store.Tx) error {
					return f.board.AgreeEndResult(ctx, tx, "p1", second.GetRevision())
				})

			}
			if when == "WhileQueued" {
				revise()
			}
			claim, err := f.claim(builder1, nil)
			if err != nil {
				t.Fatal(err)
			}
			brief := must(f, "Look at the assignment", func(ctx context.Context, tx *store.Tx) (string, error) { return Brief(ctx, tx, task) })
			if when == "WhileQueued" && strings.Contains(brief+claim.String(), "show the author") {
				t.Log("New text delivered")
				return
			}
			if when == "AfterClaim" {
				revise()
			}
			f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Indexed every report."})

			if when == "AfterFinish" {
				revise()
			}
			for _, to := range []string{"build", "verify", "review", "handover"} {
				if err := f.leadMove(id, to, false); err != nil {
					if when != "Unchanged" && when != "AfterHandover" && strings.Contains(gateRefusal(err), "E1") {
						return
					}
					t.Fatal(err)
				}
			}
			if when == "AfterHandover" {
				revise()
			}
			_, err = call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
				return f.board.ownerMoveSprint(ctx, tx, id, "done", false)
			})
			if err != nil {

				var refusal ownerError
				if when != "Unchanged" && errors.As(err, &refusal) && refusal.code == codeFailedPrecondition && strings.Contains(refusal.sentence, "E1") {
					return
				}
				t.Fatal(err)
			}
			err = move("running")
			if when == "Unchanged" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("Revision 2 received credit for work assigned under revision 1.")
			}
			if !strings.Contains(gateRefusal(err), "E1") {
				t.Fatalf("Expected a refusal naming E1, got %v", err)
			}
		})
	}
}

// The wording binds each statement on its own. A sprint delivers E1 and E2, E1 changes, and only
// work or a review that received the new E1 restores its credit.
func TestCreditFollowsTheWordingOfEachStatement(t *testing.T) {
	t.Parallel()
	other := func(title string, statements ...uint32) *linkv1.TaskSpec {
		spec := build(title, []string{title + ".go"})
		spec.Kind, spec.Statements = linkv1.TaskKind_TASK_KIND_OTHER, statements
		return spec
	}
	for _, c := range []struct {
		name string
		// first and later are the statements that the work before and after the change names.
		first, later []uint32
		again        bool
		change       []*linkv1.StatementSpec
		stale        []int
	}{
		{name: "the changed statement only", first: []uint32{1, 2}, change: []*linkv1.StatementSpec{numbered(1, "Index every report by author.")}, stale: []int{1}},
		{name: "later work names it", first: []uint32{1, 2}, later: []uint32{1}, again: true, change: []*linkv1.StatementSpec{numbered(1, "Index every report by author.")}},
		{name: "later work names another", first: []uint32{1, 2}, later: []uint32{2}, again: true, change: []*linkv1.StatementSpec{numbered(1, "Index every report by author.")}, stale: []int{1}},
		{name: "later unnamed work", again: true, change: []*linkv1.StatementSpec{numbered(1, "Index every report by author.")}, stale: []int{1}},
		{name: "unnamed work, then named", later: []uint32{1}, again: true, change: []*linkv1.StatementSpec{numbered(1, "Index every report by author.")}},
		{name: "a changed exclusion", first: []uint32{1, 2}, change: []*linkv1.StatementSpec{{Number: proto.Uint32(3), Text: "Exclude exports and prints.", Exclusion: true}}, stale: []int{1, 2}},
		{name: "a statement of no sprint", first: []uint32{1, 2}, change: []*linkv1.StatementSpec{{Text: "Print a report."}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.board.SetProjectValues(func(context.Context, *store.Tx, string) (*webv1.ProjectSettings, error) {
				return &webv1.ProjectSettings{AgentReview: proto.Bool(false)}, nil
			})
			agree := func(statements []*linkv1.StatementSpec) {
				t.Helper()
				written, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: statements})
				if err != nil {
					t.Fatal(err)
				}
				f.write("Agree", func(ctx context.Context, tx *store.Tx) error {
					return f.board.AgreeEndResult(ctx, tx, "p1", written.GetRevision())
				})
			}
			agree([]*linkv1.StatementSpec{{Text: "Index every report."}, {Text: "Search the index."}, {Text: "Exclude exports.", Exclusion: true}})
			f.leaveDefine(lead)
			id := must(f, "Plan the sprint", func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
				return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Reports", Goal: "Index reports.", Statements: []uint32{1, 2}})
			}).GetSprintId()
			work := func(title string, statements ...uint32) {
				t.Helper()
				task := f.add(id, other(title, statements...))[0].GetTaskId()
				if _, err := f.claim(builder1, nil); err != nil {
					t.Fatal(err)
				}
				f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Finished " + title + "."})
			}
			work("first", c.first...)
			f.write("Reopen", func(ctx context.Context, tx *store.Tx) error { return f.board.reopenEndResult(ctx, tx, "p1") })
			agree(c.change)
			if c.again {
				work("later", c.later...)
			}
			got := must(f, "Read the stale statements", func(ctx context.Context, tx *store.Tx) ([]int, error) {
				return unansweredStatements(ctx, tx, id)
			})
			if !slices.Equal(got, c.stale) {
				t.Fatalf("The statements without current work are %v, want %v.", got, c.stale)
			}
		})
	}
}

func TestStaleWorkStopsThePreviewAndTheOverride(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.board.SetProjectValues(func(context.Context, *store.Tx, string) (*webv1.ProjectSettings, error) {
		return &webv1.ProjectSettings{AgentReview: proto.Bool(false)}, nil
	})
	agree := func(statement *linkv1.StatementSpec) {
		t.Helper()
		written, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{statement}})
		if err != nil {
			t.Fatal(err)
		}
		f.write("Agree", func(ctx context.Context, tx *store.Tx) error {
			return f.board.AgreeEndResult(ctx, tx, "p1", written.GetRevision())
		})
	}
	agree(&linkv1.StatementSpec{Text: "Index every report."})
	f.leaveDefine(lead)
	id := must(f, "Plan the sprint", func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
		return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Reports", Goal: "Index reports.", Statements: []uint32{1}})
	}).GetSprintId()
	work := func(statements ...uint32) {
		t.Helper()
		spec := build("index", []string{"index.go"})
		spec.Kind, spec.Statements = linkv1.TaskKind_TASK_KIND_OTHER, statements
		task := f.add(id, spec)[0].GetTaskId()
		if _, err := f.claim(builder1, nil); err != nil {
			t.Fatal(err)
		}
		f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Indexed every report."})
	}
	work()
	for _, to := range []string{"build", "verify", "review", "handover"} {
		if err := f.leadMove(id, to, false); err != nil {
			t.Fatal(err)
		}
	}
	f.write("Reopen", func(ctx context.Context, tx *store.Tx) error { return f.board.reopenEndResult(ctx, tx, "p1") })
	agree(numbered(1, "Index every report by author."))
	done := func() (met bool, sentence string) {
		for _, move := range f.sprint("p1", id).GetNextMoves() {
			if move.GetToPhaseId() == "done" {
				return move.GetMet(), move.GetSentence()
			}
		}
		t.Fatal("The board shows no move to done.")
		return false, ""
	}
	met, sentence := done()
	if met || !strings.Contains(sentence, "E1") {
		t.Fatalf("The board shows the move to done as met=%t: %q", met, sentence)
	}
	override := func() error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
			return f.board.ownerMoveSprint(ctx, tx, id, "done", true)
		})
		return err
	}
	var refusal ownerError
	if err := override(); !errors.As(err, &refusal) || refusal.sentence != sentence {
		t.Fatalf("The owner's override returned %v, want the sentence of the board: %q", err, sentence)
	}
	work(1)
	if met, sentence := done(); !met {
		t.Fatalf("Work on the new wording left the move unmet: %q", sentence)
	}
	if err := override(); err != nil {
		t.Fatal(err)
	}
}

// The local server keeps its records in SQLite, which reads the same rule through its translation.
func TestStaleWorkOnSQLite(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "board.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	f := fixtureOn(t, db, workflow.Migrations(), roles.Migrations(), Migrations())
	written, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{
		{Text: "Index every report."}, {Text: "Search the index."}, {Text: "Exclude exports.", Exclusion: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	f.write("Agree", func(ctx context.Context, tx *store.Tx) error {
		return f.board.AgreeEndResult(ctx, tx, "p1", written.GetRevision())
	})
	f.leaveDefine(lead)
	id := must(f, "Plan the sprint", func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
		return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Reports", Goal: "Index reports.", Statements: []uint32{1, 2}})
	}).GetSprintId()
	task := f.add(id, build("index", []string{"index.go"}))[0].GetTaskId()
	f.write("Finish the task", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE tasks SET state = 'done' WHERE id = $1", task); err != nil {
			return err
		}
		return recordWording(ctx, tx, task, nil)
	})
	require := func(want ...int) {
		t.Helper()
		got := must(f, "Read the stale statements", func(ctx context.Context, tx *store.Tx) ([]int, error) {
			return unansweredStatements(ctx, tx, id)
		})
		if !slices.Equal(got, want) {
			t.Fatalf("The statements without current work are %v, want %v.", got, want)
		}
	}
	require()
	f.write("Change E1", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE end_result_statements SET revision = 2 WHERE number = 1")
		return err
	})
	require(1)
	f.write("Name E1 in work on the new wording", func(ctx context.Context, tx *store.Tx) error {
		if err := nameStatements(ctx, tx, task, []uint32{1}); err != nil {
			return err
		}
		return recordWording(ctx, tx, task, nil)
	})
	require(2)
}
