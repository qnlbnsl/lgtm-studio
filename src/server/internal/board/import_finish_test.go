package board

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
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
