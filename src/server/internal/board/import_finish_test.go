package board

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// An import accepts a completion only at the head that the runner read in a clean checkout. A commit
// that the agent names must be that head. A review and an assignment that may not write are exempt.
func TestImportFinishNeedsTheObservedHead(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	head, older := strings.Repeat("1", 40), strings.Repeat("2", 40)
	build := taskRow{ProjectID: "p1", Kind: linkv1.TaskKind_TASK_KIND_BUILD}
	other := taskRow{ProjectID: "p1", Kind: linkv1.TaskKind_TASK_KIND_OTHER}
	review := taskRow{ProjectID: "p1", Kind: linkv1.TaskKind_TASK_KIND_REVIEW}
	reader := taskRow{ProjectID: "p1", Kind: linkv1.TaskKind_TASK_KIND_OTHER, ReadOnlyBoundary: true}
	f.write("check the finishes of an import", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_request_id = 'import' WHERE id = 'p1'"); err != nil {
			return err
		}
		for _, test := range []struct {
			what   string
			task   taskRow
			finish *linkv1.FinishTaskRequest
			want   string
		}{
			{"a clean checkout", build, &linkv1.FinishTaskRequest{HeadCommit: &head}, ""},
			{"the head by name", build, &linkv1.FinishTaskRequest{HeadCommit: &head, Commit: &head}, ""},
			{"an older commit", build, &linkv1.FinishTaskRequest{HeadCommit: &head, Commit: &older}, "which is " + head},
			{"uncommitted changes", build, &linkv1.FinishTaskRequest{UncommittedChanges: true}, "uncommitted changes"},
			{"uncommitted changes of other work", other, &linkv1.FinishTaskRequest{UncommittedChanges: true}, "uncommitted changes"},
			{"an older commit beside uncommitted changes", build, &linkv1.FinishTaskRequest{UncommittedChanges: true, Commit: &older}, "uncommitted changes"},
			{"an unreadable checkout", build, &linkv1.FinishTaskRequest{}, "could not read your checkout"},
			{"a commit in an unreadable checkout", build, &linkv1.FinishTaskRequest{Commit: &head}, "could not read your checkout"},
			{"a review", review, &linkv1.FinishTaskRequest{UncommittedChanges: true}, ""},
			{"an assignment that may not write", reader, &linkv1.FinishTaskRequest{UncommittedChanges: true}, ""},
		} {
			err := checkWorkSaved(ctx, tx, test.task, test.finish)
			if refused := isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST); refused != (test.want != "") || err != nil && !strings.Contains(err.Error(), test.want) {
				t.Errorf("%s: got %v, want a refusal with %q.", test.what, err, test.want)
			}
		}
		return nil
	})
}

// A completion that goes to review needs a commit, because its reviewer starts there and the owner's
// permission holds it. An inspection in a shared checkout with uncommitted files has none until the
// lead commits, and a commit that the runner did not find there is refused. Work that no review follows still finishes.
func TestReviewedFinishNeedsACommit(t *testing.T) {
	t.Parallel()
	for name, fixture := range map[string]func(*testing.T) *fixture{"SQLite": personalWorkflow, "PostgreSQL": newFixture} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testReviewedFinish(t, fixture(t))
		})
	}
}

func testReviewedFinish(t *testing.T, f *fixture) {
	reviewed := true
	f.board.SetProjectValues(func(context.Context, *store.Tx, string) (*webv1.ProjectSettings, error) {
		return &webv1.ProjectSettings{AgentReview: proto.Bool(reviewed)}, nil
	})
	exec := func(query string, args ...any) {
		t.Helper()
		f.write("change the task", func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, query, args...)
			return err
		})
	}
	inspect := func(number int) string {
		t.Helper()
		sprint := f.plan(lead, fmt.Sprintf("Inspection %d", number)).GetSprintId()
		task := f.add(sprint, build("inspect", nil))[0].GetTaskId()
		exec("UPDATE tasks SET read_only_boundary = true WHERE id = $1", task)
		if _, err := f.claim(builder1, &task); err != nil {
			t.Fatal(err)
		}
		return task
	}
	finish := func(task string, req *linkv1.FinishTaskRequest) (*linkv1.FinishTaskResult, error) {
		req.TaskId, req.Summary = task, "Read the lexer."
		return call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
			return f.board.FinishTask(ctx, tx, builder1, req)
		})
	}
	complete, blocked := linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, linkv1.TaskOutcome_TASK_OUTCOME_BLOCKED
	head, invented := strings.Repeat("1", 40), strings.Repeat("2", 40)
	task := inspect(1)
	for _, test := range []struct {
		req  *linkv1.FinishTaskRequest
		want string
	}{
		{&linkv1.FinishTaskRequest{Outcome: complete, UncommittedChanges: true}, "let your lead commit a shared checkout"},
		{&linkv1.FinishTaskRequest{Outcome: complete}, "finish it as blocked"},
		{&linkv1.FinishTaskRequest{Outcome: complete, UncommittedChanges: true, Commit: &invented}, "let your lead commit a shared checkout"},
		{&linkv1.FinishTaskRequest{Outcome: complete, HeadCommit: &head, Commit: &invented}, "which is " + head},
	} {
		if _, err := finish(task, test.req); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST) || !strings.Contains(err.Error(), test.want) {
			t.Errorf("The finish without a commit of the checkout returned %v, want %q.", err, test.want)
		}
		if state := f.task(task).GetState(); state != webv1.TaskState_TASK_STATE_CLAIMED {
			t.Fatalf("The refused finish left the task in the state %v.", state)
		}
	}
	result, err := finish(task, &linkv1.FinishTaskRequest{Outcome: complete, HeadCommit: &head, Commit: &head})
	if err != nil || result.GetState() != linkv1.TaskState_TASK_STATE_REVIEW {
		t.Fatalf("The finish at the lead's commit returned %v, %v.", result, err)
	}
	exec("UPDATE tasks SET holder_agent_id = NULL, state = 'done' WHERE id = $1", task)
	if result, err := finish(inspect(2), &linkv1.FinishTaskRequest{Outcome: blocked, UncommittedChanges: true}); err != nil || result.GetState() != linkv1.TaskState_TASK_STATE_BLOCKED {
		t.Fatalf("The blocked finish returned %v, %v.", result, err)
	}
	exec("UPDATE tasks SET holder_agent_id = NULL WHERE state = 'blocked'")
	reviewed = false
	if result, err := finish(inspect(3), &linkv1.FinishTaskRequest{Outcome: complete, UncommittedChanges: true, Commit: &invented}); err != nil || result.GetState() != linkv1.TaskState_TASK_STATE_DONE {
		t.Fatalf("The finish that no review follows returned %v, %v.", result, err)
	}
}
