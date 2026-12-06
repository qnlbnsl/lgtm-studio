package projects_test

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestRepositoryAttachmentKeepsTheMarkOfTheFolder holds issue 1718 on the server: a folder is
// attached only with the mark that its client reports, a look at a held folder names the stored
// mark and the row, a folder with another mark at the same path is refused as changed, and the
// stored mark is never replaced. A folder held without a mark never takes one: the owner decided on
// 2026-12-05 that nothing attached before the mark is adopted (issue 1982). The look names the row
// as an attached folder without a mark, which its client refuses, and every report is refused as a
// changed folder.
func TestRepositoryAttachmentKeepsTheMarkOfTheFolder(t *testing.T) {
	f := newReportFixture(t, reportControls{})
	const checkout = "/workspace/marked"
	write := func(apply func(ctx context.Context, tx *store.Tx) error) error {
		t.Helper()
		return f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := f.registry.Lock(ctx, tx, f.machine); err != nil {
				return err
			}
			return apply(ctx, tx)
		})
	}
	type issued struct {
		op     reportOperation
		caller *storetest.Task[operationResult]
		target *linkv1.FolderTarget
	}
	issue := func() issued {
		t.Helper()
		op, caller := startRepositoryAdd(t, f, f.machine, nil, checkout)
		var command linkv1.Command
		payload := repositoryObserve[[]byte](t, f, "SELECT payload FROM link_commands WHERE id = $1", op.command)
		if err := proto.Unmarshal(payload, &command); err != nil {
			t.Fatalf("the folder command could not be read: %v", err)
		}
		return issued{op, caller, command.GetLookAtFolder().GetAttached()}
	}
	report := func(c issued, mark *string) operationResult {
		t.Helper()
		seen := repositoryOrigin{}.report(c.op, checkout)
		seen.GetFacts().AttachmentMark = mark
		if err := write(func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyFolderSeen(ctx, tx, f.machine, seen)
		}); err != nil {
			t.Fatalf("the report did not apply: %v", err)
		}
		return c.caller.Wait(t)
	}
	add := func(mark *string) (reportOperation, operationResult, *linkv1.FolderTarget) {
		t.Helper()
		c := issue()
		return c.op, report(c, mark), c.target
	}
	stored := func() *string {
		t.Helper()
		return repositoryObserve[*string](t, f,
			"SELECT attachment_mark FROM repository_folders WHERE machine_id = $1 AND resolved_path = $2", f.machine, checkout)
	}
	requireStored := func(want *string, why string) {
		t.Helper()
		got := stored()
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Fatalf("%s: the folder holds the mark %v, want %v", why, got, want)
		}
	}
	requireFailed := func(op reportOperation, failure, why string) {
		t.Helper()
		if row := f.row(t, op); row.state != "failed" || row.failure != failure {
			t.Fatalf("%s ended %s with %q, want failed with %s", why, row.state, row.failure, failure)
		}
	}

	for _, mark := range []*string{nil, new("0123456789ABCDEF0123456789ABCDEF"), new("short")} {
		op, _, _ := add(mark)
		requireFailed(op, "folder_not_marked", "a report without a valid mark")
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
	requireStored(&first, "the first attachment")
	row := repositoryObserve[string](t, f, "SELECT id FROM repository_folders WHERE resolved_path = $1", checkout)

	// The folder at the path was replaced, and the owner adds it again: the look names the stored
	// mark and the row, and the report of another mark is refused.
	replaced := "22222222222222222222222222222222"
	op, _, target = add(&replaced)
	if target.GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED || target.GetAttachmentMark() != first ||
		target.GetFolderId() != row {
		t.Fatalf("the look at the held folder named %v, want the stored mark and the row %s", target, row)
	}
	requireFailed(op, "folder_changed", "adding a replaced folder")
	requireStored(&first, "a refused add")
	op, result, _ = add(&first)
	requireRepositoryAdd(t, f, op, result)
	requireStored(&first, "adding the same folder again")

	// A folder held without a mark: the look names the row as an attached folder without a mark,
	// and a report with any mark is refused as a changed folder and stores nothing.
	f.exec(t, "UPDATE repository_folders SET attachment_mark = NULL WHERE resolved_path = $1", checkout)
	third := "33333333333333333333333333333333"
	for _, mark := range []string{third, first} {
		op, _, target = add(&mark)
		if target.GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED || target.AttachmentMark != nil ||
			target.GetFolderId() != row {
			t.Fatalf("the look at a folder held without a mark named %v, want the row %s as attached without a mark", target, row)
		}
		requireFailed(op, "folder_changed", "a report for a folder held without a mark")
		requireStored(nil, "a report for a folder held without a mark")
	}
}

// TestInspectThroughAnotherSpellingComparesTheSavedFolder holds issue 1977 and review M1: an
// inspection typed with another spelling of a saved folder's path carries no target, and the
// server compares its facts with the saved attachment at the resolved path. Another mark or no
// mark is a changed folder, and the stored mark passes.
func TestInspectThroughAnotherSpellingComparesTheSavedFolder(t *testing.T) {
	f := newReportFixture(t, reportControls{})
	const checkout = "/workspace/checkout"
	apply := func(seen *linkv1.FolderSeen) {
		t.Helper()
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := f.registry.Lock(ctx, tx, f.machine); err != nil {
				return err
			}
			return f.service.ApplyFolderSeen(ctx, tx, f.machine, seen)
		}); err != nil {
			t.Fatalf("the report did not apply: %v", err)
		}
	}
	op, caller := startRepositoryAdd(t, f, f.machine, nil, checkout)
	apply(repositoryOrigin{}.report(op, checkout))
	requireRepositoryAdd(t, f, op, caller.Wait(t))

	other := "22222222222222222222222222222222"
	stored := reportAttachmentMark
	for _, tc := range []struct {
		name, state, failure string
		mark                 *string
	}{
		{"another mark", "failed", "folder_changed", &other},
		{"no mark", "failed", "folder_changed", nil},
		{"the stored mark", "succeeded", "", &stored},
	} {
		inspect := f.admit(t, "inspect with "+tc.name, false)
		seen := inspect.facts()
		if seen.GetFacts().GetResolvedPath() != checkout {
			t.Fatalf("the fixture's facts name %s, want the saved folder", seen.GetFacts().GetResolvedPath())
		}
		seen.GetFacts().AttachmentMark = tc.mark
		apply(seen)
		if row := f.row(t, inspect); row.state != tc.state || row.failure != tc.failure {
			t.Errorf("an inspection with %s ended %s with %q, want %s with %q", tc.name, row.state, row.failure, tc.state, tc.failure)
		}
	}
}
