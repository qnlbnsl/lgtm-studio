package board

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// A brief holds the first statements only. The others count once the worker has read them.
func TestRecheckScope(t *testing.T) {
	for _, engine := range []string{"Postgres", "SQLite"} {
		for _, mode := range []string{"Skip", "OtherReader", "Reread", "All", "Revised"} {
			t.Run(engine+"/"+mode, func(t *testing.T) {
				var f *fixture
				if engine == "SQLite" {
					db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "board.sqlite"))
					if err != nil {
						t.Fatal(err)
					}
					f = fixtureOn(t, db, workflow.Migrations(), roles.Migrations(), Migrations())
				} else {
					f = newFixture(t)
				}
				f.board.SetProjectValues(func(context.Context, *store.Tx, string) (*webv1.ProjectSettings, error) {
					return &webv1.ProjectSettings{AgentReview: proto.Bool(false)}, nil
				})
				specs := []*linkv1.StatementSpec{{Text: "Index every report."}}
				for range 24 {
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
				f.write("Reopen while queued", func(ctx context.Context, tx *store.Tx) error {
					return f.board.reopenEndResult(ctx, tx, "p1")
				})
				const changed = "Index every report by title."
				rev, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{numbered(1, changed)}})
				if err != nil {
					t.Fatal(err)
				}
				f.write("Agree while queued", func(ctx context.Context, tx *store.Tx) error {
					return f.board.AgreeEndResult(ctx, tx, "p1", rev.GetRevision())
				})
				claim, err := f.claim(builder1, nil)
				if err != nil || claim.GetTask().NextScopeAfter == nil || !strings.Contains(claim.GetTask().GetScope(), changed) {
					t.Fatalf("The claim returned %.300v, %v. It wants the statement and the place of the next page.", claim, err)
				}

				readPage := func(reader string, after *uint32) *uint32 {
					return must(f, "read_task", func(ctx context.Context, tx *store.Tx) (*linkv1.ReadTaskResult, error) {
						return f.board.ReadTask(ctx, tx, reader, &linkv1.ReadTaskRequest{TaskId: task, ScopeAfter: after})
					}).NextScopeAfter
				}
				brief := must(f, "Get the assignment brief", func(ctx context.Context, tx *store.Tx) (string, error) { return Brief(ctx, tx, task) })
				if !strings.Contains(brief, changed) || !strings.Contains(brief, "No export.") || !strings.Contains(claim.GetTask().GetScope(), "No export.") {
					t.Fatal("The brief and claim each need both the new wording and the exclusion.")
				}
				if mode == "Revised" {
					f.write("Reopen", func(ctx context.Context, tx *store.Tx) error { return f.board.reopenEndResult(ctx, tx, "p1") })
					updated, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{numbered(1, "Index every report by author.")}})
					if err != nil {
						t.Fatal(err)
					}
					f.write("Agree again", func(ctx context.Context, tx *store.Tx) error {
						return f.board.AgreeEndResult(ctx, tx, "p1", updated.GetRevision())
					})
				}
				reader := builder1
				if mode == "OtherReader" {
					reader = builder2
				}
				after := claim.GetTask().NextScopeAfter
				if mode == "Skip" {
					after = readPage(builder2, after)
					if after == nil {
						t.Fatal("scope needs at least three pages")
					}
				}
				if mode == "Reread" || mode == "Revised" {
					zero := uint32(0)
					after = &zero
				}
				for steps := 0; after != nil; steps++ {
					if steps > 12 {
						t.Fatal("non-advancing cursor")
					}
					after = readPage(reader, after)
				}
				f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Indexed every report."})
				open := must(f, "Read the open statements", func(ctx context.Context, tx *store.Tx) ([]int, error) {
					return unansweredStatements(ctx, tx, sprint)
				})
				read := mode == "All" || mode == "Reread"
				if (len(open) == 0) != read {
					t.Fatalf("The open statements are %v after read = %v.", open, read)
				}
			})
		}
	}

}

func TestRecheckLinkedAction(t *testing.T) {
	f := newFixture(t)
	var wakes wakeRecorder
	wakes.install(f)
	send := func() (*linkv1.PostResult, error) {
		return f.post(builder1, &linkv1.PostRequest{ToLead: true, Kind: linkv1.PostKind_POST_KIND_REQUEST, Text: "Merge the parser.", ActionRequired: true})
	}
	result, err := send()
	if err != nil || len(wakes.take()) != 1 {
		t.Fatalf("First action: %v", err)
	}
	f.write("Age the action by fourteen minutes", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE posts SET sent_at=sent_at-interval '14 minutes' WHERE id=$1", result.GetPostId())
		return err
	})
	if _, err = send(); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST) || len(wakes.take()) != 0 {
		t.Fatalf("The action repeated at 14 minutes: %v", err)
	}
	_, err = f.post(lead, &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_ANSWER, Text: "I am done.", ReplyToPostId: &result.PostId})
	if err != nil {
		t.Fatal(err)
	}
	wakes.take()
	if _, err = send(); err != nil || len(wakes.take()) != 1 {
		t.Fatalf("A linked response did not release the action: %v", err)
	}
}
