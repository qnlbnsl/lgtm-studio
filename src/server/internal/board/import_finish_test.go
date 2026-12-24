package board

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// An import refuses a completion that leaves uncommitted work, also when it names an older commit. It
// accepts work that only read: a clean checkout, a review and an assignment that may not write.
func TestImportFinishRefusesUncommittedWork(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	commit := "1111111111111111111111111111111111111111"
	build := taskRow{ProjectID: "p1", Kind: linkv1.TaskKind_TASK_KIND_BUILD}
	other := taskRow{ProjectID: "p1", Kind: linkv1.TaskKind_TASK_KIND_OTHER}
	review := taskRow{ProjectID: "p1", Kind: linkv1.TaskKind_TASK_KIND_REVIEW}
	reader := taskRow{ProjectID: "p1", Kind: linkv1.TaskKind_TASK_KIND_OTHER, ReadOnlyBoundary: true}
	f.write("check the finishes of an import", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_request_id = 'import' WHERE id = 'p1'"); err != nil {
			return err
		}
		for _, test := range []struct {
			what    string
			task    taskRow
			finish  *linkv1.FinishTaskRequest
			refused bool
		}{
			{"a build with uncommitted changes", build, &linkv1.FinishTaskRequest{UncommittedChanges: true}, true},
			{"other work with uncommitted changes", other, &linkv1.FinishTaskRequest{UncommittedChanges: true}, true},
			{"an older commit beside uncommitted changes", build, &linkv1.FinishTaskRequest{UncommittedChanges: true, Commit: &commit}, true},
			{"a clean checkout", build, &linkv1.FinishTaskRequest{HeadCommit: &commit}, false},
			{"a checkout that cannot be read", build, &linkv1.FinishTaskRequest{}, false},
			{"a review", review, &linkv1.FinishTaskRequest{UncommittedChanges: true}, false},
			{"an assignment that may not write", reader, &linkv1.FinishTaskRequest{UncommittedChanges: true}, false},
		} {
			err := checkWorkSaved(ctx, tx, test.task, test.finish)
			if refused := isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST); refused != test.refused || err != nil && !refused {
				t.Errorf("%s: got %v, want a refusal: %t.", test.what, err, test.refused)
			}
		}
		return nil
	})
}
