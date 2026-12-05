package projects_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestRepositoryAttachmentKeepsTheMarkOfTheFolder holds issue 1718 on the server: a folder is
// attached only with the mark that its client reports, a look at a held folder names the stored
// mark and the row, a folder with another mark at the same path is refused as changed, and the
// stored mark is never replaced. A folder held without a mark takes one mark once, only through
// AdoptAttachmentMark for its row; a report by path alone adopts nothing, and a folder that
// replaced the attached one between two commands issued while the row held no mark is refused.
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
	adopt := func(folderID, path, mark string) error {
		t.Helper()
		// The write masks an error, so the refusal is taken inside it, as Link's call does.
		var refusal error
		if err := write(func(ctx context.Context, tx *store.Tx) error {
			refusal = f.service.AdoptAttachmentMark(ctx, tx, f.machine,
				&linkv1.AdoptAttachmentMarkRequest{FolderId: folderID, ResolvedPath: path, AttachmentMark: mark})
			return refusal
		}); err != nil && refusal == nil {
			t.Fatalf("the offer did not apply: %v", err)
		}
		return refusal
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

	// A folder that holds a mark accepts the same mark again and refuses another one.
	if err := adopt(row, checkout, first); err != nil {
		t.Fatalf("an offer of the stored mark was refused: %v", err)
	}
	if err := adopt(row, checkout, replaced); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("an offer of another mark gave %v, want a refusal", err)
	}
	requireStored(&first, "an offer for a folder with a mark")

	// A folder held without a mark, as the migration leaves a folder attached before the mark: the
	// look names the row for adoption, and a report by path alone adopts nothing.
	f.exec(t, "UPDATE repository_folders SET attachment_mark = NULL WHERE resolved_path = $1", checkout)
	third := "33333333333333333333333333333333"
	op, _, target = add(&third)
	if target.GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK || target.AttachmentMark != nil ||
		target.GetFolderId() != row {
		t.Fatalf("the look at a folder held without a mark named %v, want the row %s without a mark", target, row)
	}
	requireFailed(op, "folder_changed", "a report by path alone")
	requireStored(nil, "a report by path alone")

	// An offer for another path, or for a row that the machine does not hold, is refused.
	if err := adopt(row, "/workspace/other", third); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("an offer for another path gave %v, want a refusal", err)
	}
	if err := adopt("0b6a9b4e-3f1c-4d2a-9c11-5e7f00a1b2c3", checkout, third); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("an offer for an unknown row gave %v, want a refusal", err)
	}
	requireStored(nil, "refused offers")

	// Two commands are issued while the row holds no mark. The first folder's mark is accepted and
	// attached. The folder is then replaced at the path, and the second command's offer of the new
	// folder's mark is refused, as is its report.
	one, two := issue(), issue()
	for _, c := range []issued{one, two} {
		if c.target.GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED_WITHOUT_MARK || c.target.GetFolderId() != row {
			t.Fatalf("a command issued while the row held no mark named %v", c.target)
		}
	}
	if err := adopt(row, checkout, third); err != nil {
		t.Fatalf("the first offer was refused: %v", err)
	}
	requireRepositoryAdd(t, f, one.op, report(one, &third))
	requireStored(&third, "the first adoption")
	fourth := "44444444444444444444444444444444"
	if err := adopt(row, checkout, fourth); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("the offer of the replaced folder gave %v, want a refusal", err)
	}
	report(two, &fourth)
	requireFailed(two.op, "folder_changed", "the second command in the replaced folder")
	requireStored(&third, "the replaced folder")
}
