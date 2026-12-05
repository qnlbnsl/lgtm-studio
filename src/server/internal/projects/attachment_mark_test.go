package projects_test

import (
	"context"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestRepositoryAttachmentKeepsTheMarkOfTheFolder holds issue 1718 on the server: a folder is
// attached only with the mark that its client reports, and a folder that is added again at the
// same path takes the mark of the folder that is there now.
func TestRepositoryAttachmentKeepsTheMarkOfTheFolder(t *testing.T) {
	f := newReportFixture(t, reportControls{})
	const checkout = "/workspace/marked"
	add := func(mark *string) (reportOperation, operationResult) {
		t.Helper()
		op, caller := startRepositoryAdd(t, f, f.machine, nil, checkout)
		seen := repositoryOrigin{}.report(op, checkout)
		seen.GetFacts().AttachmentMark = mark
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := f.registry.Lock(ctx, tx, f.machine); err != nil {
				return err
			}
			return f.service.ApplyFolderSeen(ctx, tx, f.machine, seen)
		}); err != nil {
			t.Fatalf("the folder report did not apply: %v", err)
		}
		return op, caller.Wait(t)
	}
	stored := func() string {
		t.Helper()
		return repositoryObserve[string](t, f,
			"SELECT attachment_mark FROM repository_folders WHERE machine_id = $1 AND resolved_path = $2", f.machine, checkout)
	}

	for _, mark := range []*string{nil, new("0123456789ABCDEF0123456789ABCDEF"), new("short")} {
		op, _ := add(mark)
		if row := f.row(t, op); row.state != "failed" || row.failure != "folder_not_marked" {
			t.Fatalf("a report with the mark %v ended %s with %q, want failed with folder_not_marked", mark, row.state, row.failure)
		}
	}
	if n := repositoryObserve[int64](t, f, "SELECT count(*) FROM repository_folders WHERE resolved_path = $1", checkout); n != 0 {
		t.Fatal("a folder without a valid mark was attached")
	}

	first := "11111111111111111111111111111111"
	op, result := add(&first)
	requireRepositoryAdd(t, f, op, result)
	if got := stored(); got != first {
		t.Fatalf("the attachment stored the mark %q, want %q", got, first)
	}

	// The folder at the path was replaced, and the owner adds it again.
	replaced := "22222222222222222222222222222222"
	op, result = add(&replaced)
	requireRepositoryAdd(t, f, op, result)
	if got := stored(); got != replaced {
		t.Fatalf("adding the path again kept the mark %q, want the new folder's %q", got, replaced)
	}
}
