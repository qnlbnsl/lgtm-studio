package projects_test

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestRepositoryAttachmentKeepsTheMarkOfTheFolder holds issue 1718 on the server: a folder is
// attached only with the mark that its client reports, a look at a held folder names the stored
// mark, a folder with another mark at the same path is refused as changed, and the stored mark is
// never replaced. A folder held without a mark adopts one mark once, by an add or by the client's
// report, and a folder that holds a mark never adopts another.
func TestRepositoryAttachmentKeepsTheMarkOfTheFolder(t *testing.T) {
	f := newReportFixture(t, reportControls{})
	const checkout = "/workspace/marked"
	write := func(apply func(ctx context.Context, tx *store.Tx) error) {
		t.Helper()
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := f.registry.Lock(ctx, tx, f.machine); err != nil {
				return err
			}
			return apply(ctx, tx)
		}); err != nil {
			t.Fatalf("the report did not apply: %v", err)
		}
	}
	add := func(mark *string) (reportOperation, operationResult, *linkv1.FolderTarget) {
		t.Helper()
		op, caller := startRepositoryAdd(t, f, f.machine, nil, checkout)
		var command linkv1.Command
		payload := repositoryObserve[[]byte](t, f, "SELECT payload FROM link_commands WHERE id = $1", op.command)
		if err := proto.Unmarshal(payload, &command); err != nil {
			t.Fatalf("the folder command could not be read: %v", err)
		}
		seen := repositoryOrigin{}.report(op, checkout)
		seen.GetFacts().AttachmentMark = mark
		write(func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyFolderSeen(ctx, tx, f.machine, seen)
		})
		return op, caller.Wait(t), command.GetLookAtFolder().GetAttached()
	}
	adopt := func(mark string) {
		t.Helper()
		write(func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAttachmentMarkAdopted(ctx, tx, f.machine,
				&linkv1.AttachmentMarkAdopted{ResolvedPath: checkout, AttachmentMark: mark})
		})
	}
	stored := func() *string {
		t.Helper()
		return repositoryObserve[*string](t, f,
			"SELECT attachment_mark FROM repository_folders WHERE machine_id = $1 AND resolved_path = $2", f.machine, checkout)
	}
	requireStored := func(want string, why string) {
		t.Helper()
		if got := stored(); got == nil || *got != want {
			t.Fatalf("%s: the folder holds the mark %v, want %q", why, got, want)
		}
	}

	for _, mark := range []*string{nil, new("0123456789ABCDEF0123456789ABCDEF"), new("short")} {
		op, _, _ := add(mark)
		if row := f.row(t, op); row.state != "failed" || row.failure != "folder_not_marked" {
			t.Fatalf("a report with the mark %v ended %s with %q, want failed with folder_not_marked", mark, row.state, row.failure)
		}
	}
	if n := repositoryObserve[int64](t, f, "SELECT count(*) FROM repository_folders WHERE resolved_path = $1", checkout); n != 0 {
		t.Fatal("a folder without a valid mark was attached")
	}

	first := "11111111111111111111111111111111"
	op, result, target := add(&first)
	requireRepositoryAdd(t, f, op, result)
	if target != nil {
		t.Fatalf("the look at a path that the server does not hold named the folder %v", target)
	}
	requireStored(first, "the first attachment")

	// The folder at the path was replaced, and the owner adds it again: the look names the stored
	// mark, and the report of another mark is refused.
	replaced := "22222222222222222222222222222222"
	op, _, target = add(&replaced)
	if target.GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED || target.GetAttachmentMark() != first {
		t.Fatalf("the look at the held folder named %v, want the stored mark", target)
	}
	if row := f.row(t, op); row.state != "failed" || row.failure != "folder_changed" {
		t.Fatalf("adding a replaced folder ended %s with %q, want failed with folder_changed", row.state, row.failure)
	}
	requireStored(first, "a refused add")
	op, result, _ = add(&first)
	requireRepositoryAdd(t, f, op, result)
	requireStored(first, "adding the same folder again")

	// A folder that holds a mark never adopts another one.
	adopt(replaced)
	requireStored(first, "an adoption for a folder with a mark")

	// A folder held without a mark, as the migration leaves a folder attached before the mark,
	// adopts the mark of the next add once.
	f.exec(t, "UPDATE repository_folders SET attachment_mark = NULL WHERE resolved_path = $1", checkout)
	third := "33333333333333333333333333333333"
	op, result, target = add(&third)
	requireRepositoryAdd(t, f, op, result)
	if target.GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK || target.AttachmentMark != nil {
		t.Fatalf("the look at a folder held without a mark named %v, want one without a mark", target)
	}
	requireStored(third, "an add of a folder held without a mark")

	// The client's report of an adoption stores the mark once.
	f.exec(t, "UPDATE repository_folders SET attachment_mark = NULL WHERE resolved_path = $1", checkout)
	fourth := "44444444444444444444444444444444"
	adopt(fourth)
	requireStored(fourth, "the first adoption")
	adopt("55555555555555555555555555555555")
	requireStored(fourth, "a second adoption")
}
