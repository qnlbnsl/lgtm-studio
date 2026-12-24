package board

import (
	"context"
	"errors"

	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A brief holds the first statements only. The others count once the worker has read them.
func TestLongScopeCountsWhatWasRead(t *testing.T) {
	for _, read := range []bool{false, true} {
		t.Run(map[bool]string{false: "Unread", true: "Read"}[read], func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.board.SetProjectValues(func(context.Context, *store.Tx, string) (*webv1.ProjectSettings, error) {
				return &webv1.ProjectSettings{AgentReview: proto.Bool(false)}, nil
			})
			specs := []*linkv1.StatementSpec{{Text: "Index every report."}}
			for range 12 {
				specs = append(specs, &linkv1.StatementSpec{Text: strings.Repeat("No export. ", 100), Exclusion: true})
			}
			written, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: specs})
			if err != nil {
				t.Fatal(err)
			}
			f.write("Agree", func(ctx context.Context, tx *store.Tx) error {
				return f.board.AgreeEndResult(ctx, tx, "p1", written.GetRevision())
			})
			f.leaveDefine(lead)
			sprint := must(f, "Plan the sprint", func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
				return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Reports", Goal: "Index reports.", Statements: []uint32{1}})
			}).GetSprintId()
			spec := build("index", []string{"index.go"})
			spec.Kind = linkv1.TaskKind_TASK_KIND_OTHER
			task := f.add(sprint, spec)[0].GetTaskId()
			claim, err := f.claim(builder1, nil)
			if err != nil || claim.GetTask().NextScopeAfter == nil || !strings.Contains(claim.GetTask().GetScope(), "Index every report.") {
				t.Fatalf("The claim returned %.300v, %v. It wants the statement and the place of the next page.", claim, err)
			}
			for after := claim.GetTask().NextScopeAfter; read && after != nil; {
				page := must(f, "read_task", func(ctx context.Context, tx *store.Tx) (*linkv1.ReadTaskResult, error) {
					return f.board.ReadTask(ctx, tx, builder1, &linkv1.ReadTaskRequest{TaskId: task, ScopeAfter: after})
				})
				after = page.NextScopeAfter
			}
			f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Indexed every report."})
			open := must(f, "Read the open statements", func(ctx context.Context, tx *store.Tx) ([]int, error) {
				return unansweredStatements(ctx, tx, sprint)
			})
			if (len(open) == 0) != read {
				t.Fatalf("The open statements are %v after read = %v.", open, read)
			}
		})
	}
}

// Change the requirement while the original brief is still queued.
// Change E1 through the board before completion, with agent review disabled.
func TestReviewRewordedWhileQueued(t *testing.T) {
	for _, when := range []string{"Unchanged", "WhileQueued"} {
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
			f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Indexed every report."})

			for _, to := range []string{"build", "verify", "review", "handover"} {
				if err := f.leadMove(id, to, false); err != nil {
					if when != "Unchanged" && strings.Contains(gateRefusal(err), "E1") {
						return
					}
					t.Fatal(err)
				}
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
				t.Fatal("Revision 2 received credit without the new requirement in the claim or assignment brief.")
			}
			if !strings.Contains(gateRefusal(err), "E1") {
				t.Fatalf("Expected a refusal naming E1, got %v", err)
			}
		})
	}
}
