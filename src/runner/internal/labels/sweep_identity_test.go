package labels_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/labels"
)

// replaceWithAnotherRepository removes the main checkout at main and makes another repository there,
// with one commit and an old file at the scratch path name.
func replaceWithAnotherRepository(t *testing.T, main, name string, now time.Time) string {
	t.Helper()
	if err := os.RemoveAll(main); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, main, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(main, "other.txt"), "another history\n")
	gitRun(t, main, "add", "other.txt")
	gitRun(t, main, "commit", "-q", "-m", "another first")
	only := filepath.Join(main, filepath.FromSlash(name))
	writeFile(t, only, "the only copy\n")
	age(t, only, now, 40)
	return only
}

// TestSweepSkipsAnotherRepositoryAtTheSavedPath is the review's scenario of issue 2033: a Scratch
// label was applied, another repository was put at the saved path, and the same label command was
// refused. The sweep must not archive or delete a file of the new repository, and the labels stay
// for the folder that comes back.
func TestSweepSkipsAnotherRepositoryAtTheSavedPath(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	main, _ := repository(t)
	state := t.TempDir()
	store := labels.Open(state)
	if err := apply(ctx, t, store, main, command(1, scratch("notes"))); err != nil {
		t.Fatal(err)
	}
	saved := folderTarget(t, main)
	only := replaceWithAnotherRepository(t, main, "notes/kept.txt", now)

	again := command(1, scratch("notes"))
	again.CheckoutPath, again.FolderTarget = main, saved
	if err := store.ApplyCommand(ctx, again); err == nil {
		t.Fatal("the label command for the saved repository was accepted by another repository")
	}
	sweepTwice(ctx, t, store, now)
	if !exists(only) {
		t.Fatal("the sweep moved a file of another repository at the saved path")
	}
	if exists(filepath.Join(labels.ArchiveFolder(state, folderID), "notes", "kept.txt")) {
		t.Fatal("the file of another repository reached the saved repository's archive")
	}
	record, found, err := store.Record(folderID)
	if err != nil || !found || len(record.Paths) != 1 || record.Checkout != main {
		t.Fatalf("the labels of the refused folder did not stay: %+v, %v, %v", record, found, err)
	}
}

// sweepTwice sweeps at now and again after an archived file's 30 days.
func sweepTwice(ctx context.Context, t *testing.T, store *labels.Store, now time.Time) {
	t.Helper()
	for _, when := range []time.Time{now, now.Add(31 * 24 * time.Hour)} {
		if err := store.Sweep(ctx, when); err != nil {
			t.Fatalf("Sweep: %v", err)
		}
	}
}

// TestSweepSkipsLabelsAppliedBeforeTheRootsWereKnown is the review's second blocker of issue 2033: a
// label was applied to a folder without a commit, so the record holds no roots, and another
// repository took the path before the first sweep. The sweep must not take the roots it finds there
// as the record's; an unbound record moves and deletes nothing.
func TestSweepSkipsLabelsAppliedBeforeTheRootsWereKnown(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(base, "repo")
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, main, "init", "-q", "-b", "main")
	state := t.TempDir()
	store := labels.Open(state)
	cmd := command(1, scratch("notes"))
	cmd.CheckoutPath = main
	cmd.FolderTarget = &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, FolderId: folderID}
	if err := store.ApplyCommand(ctx, cmd); err != nil {
		t.Fatalf("ApplyCommand for a folder without a commit: %v", err)
	}
	only := replaceWithAnotherRepository(t, main, "notes/kept.txt", now)

	sweepTwice(ctx, t, store, now)
	if !exists(only) {
		t.Fatal("the sweep moved a file of the repository that took the path of an unbound record")
	}
	if record, _, _ := store.Record(folderID); len(record.Roots) != 0 {
		t.Fatalf("the sweep bound the record to the roots it found at the path: %v", record.Roots)
	}
}

// TestSweepSkipsAMovedWorktreeWhosePathHoldsAnotherCheckout is the review's first blocker of issue
// 2033: a linked worktree was moved without Git, so Git still lists its old path, and a clone of the
// same history now lives there. The clone shares the record's roots, but its own Git association
// names another common Git folder, so the sweep leaves its files alone.
func TestSweepSkipsAMovedWorktreeWhosePathHoldsAnotherCheckout(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	main, worktree := repository(t)
	state := t.TempDir()
	store := labels.Open(state)
	if err := apply(ctx, t, store, main, command(1, scratch("notes"))); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(worktree, worktree+"-moved"); err != nil {
		t.Fatal(err)
	}
	gitRun(t, filepath.Dir(main), "clone", "-q", main, worktree)
	only := filepath.Join(worktree, "notes", "kept.txt")
	writeFile(t, only, "the only copy\n")
	age(t, only, now, 40)
	if listed := gitRun(t, main, "worktree", "list", "--porcelain"); !strings.Contains(listed, "worktree "+worktree+"\n") {
		t.Fatalf("Git no longer lists the old path:\n%s", listed)
	}

	sweepTwice(ctx, t, store, now)
	if !exists(only) {
		t.Fatal("the sweep moved a file of a clone at the old path of a moved worktree")
	}
}

// TestRestoreRefusesAReplacedCheckout is the review's archive finding of issue 2033: the archive of an
// attached folder may only be restored into the checkout that still holds its repository. After
// another repository took the path, a restore is refused and writes nothing there.
func TestRestoreRefusesAReplacedCheckout(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Now()
	main, _ := repository(t)
	state := t.TempDir()
	store := labels.Open(state)
	if err := apply(ctx, t, store, main, command(1, scratch("notes"))); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(main, "notes", "a.txt")
	writeFile(t, file, "kept\n")
	age(t, file, now, 9)
	if err := store.Sweep(ctx, now); err != nil {
		t.Fatal(err)
	}
	saved := folderTarget(t, main)
	if listed, err := store.ListArchive(ctx, main, saved); err != nil || len(listed) != 1 {
		t.Fatalf("ListArchive = %v, %v", listed, err)
	}
	replaceWithAnotherRepository(t, main, "other/b.txt", now)

	if err := store.RestoreArchived(ctx, main, "notes/a.txt", saved); !isKind(err, linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED) {
		t.Fatalf("Restore into another repository = %v, want FOLDER_CHANGED", err)
	}
	if exists(file) {
		t.Fatal("the restore wrote an archived file into another repository")
	}
	if !exists(filepath.Join(labels.ArchiveFolder(state, folderID), "notes", "a.txt")) {
		t.Fatal("the refused restore lost the archived file")
	}
}

// emptyTarget names the attached folder while the server knows no roots for it.
func emptyTarget() *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, FolderId: folderID}
}

// TestAReplayedLabelNeverRebindsToAnotherHistory is the reconnect scenario of the narrow look at the
// scratch sweep (issue 2033). The first commit of an attached folder is made while the server knows
// no roots, a Scratch label binds the record to the roots observed there, and a file is archived.
// Another repository then takes the path, and the runner reconnects, so the same revision arrives
// again with an empty target. The replay is refused, the binding stays, and neither the archived file
// nor the other repository's file is moved or deleted. A restore with the empty target is refused.
func TestAReplayedLabelNeverRebindsToAnotherHistory(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	main, _ := repository(t)
	state := t.TempDir()
	store := labels.Open(state)
	label := func() *linkv1.FileLabels {
		cmd := command(1, scratch("notes"))
		cmd.CheckoutPath, cmd.FolderTarget = main, emptyTarget()
		return cmd
	}
	if err := store.ApplyCommand(ctx, label()); err != nil {
		t.Fatal(err)
	}
	bound, _, _ := store.Record(folderID)
	if len(bound.Roots) == 0 {
		t.Fatal("the label's own application did not bind the record")
	}
	draft := filepath.Join(main, "notes", "draft.txt")
	writeFile(t, draft, "the original\n")
	age(t, draft, now, 9)
	if err := store.Sweep(ctx, now); err != nil {
		t.Fatal(err)
	}
	archived := filepath.Join(labels.ArchiveFolder(state, folderID), "notes", "draft.txt")
	if !exists(archived) {
		t.Fatal("the bound sweep did not archive the old file")
	}

	if err := os.Rename(main, main+"-aside"); err != nil {
		t.Fatal(err)
	}
	only := replaceWithAnotherRepository(t, main, "notes/kept.txt", now)
	if err := store.ApplyCommand(ctx, label()); !errors.Is(err, folders.ErrOtherRepository) {
		t.Fatalf("the replayed label for another history gave %v, want ErrOtherRepository", err)
	}
	if record, _, _ := store.Record(folderID); !slices.Equal(record.Roots, bound.Roots) {
		t.Fatalf("the replay rebound the record to %v, want %v", record.Roots, bound.Roots)
	}
	sweepTwice(ctx, t, store, now)
	if !exists(only) || !exists(archived) {
		t.Fatalf("the sweep after the replay moved the other repository's file (%v) or expired the archive (%v)",
			!exists(only), !exists(archived))
	}
	if err := store.RestoreArchived(ctx, main, "notes/draft.txt", emptyTarget()); !isKind(err, linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED) {
		t.Fatalf("a restore into the other repository gave %v, want FOLDER_CHANGED", err)
	}
}

// TestAReplayedLabelDoesNotBindAnUnboundRecord: a label applied before the folder had a commit keeps
// an unbound record, and the same revision sent again after a reconnect, with the server still
// knowing no roots, does not bind it to whatever the path holds now.
func TestAReplayedLabelDoesNotBindAnUnboundRecord(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(base, "repo")
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, main, "init", "-q", "-b", "main")
	store := labels.Open(t.TempDir())
	label := func() *linkv1.FileLabels {
		cmd := command(1, scratch("notes"))
		cmd.CheckoutPath, cmd.FolderTarget = main, emptyTarget()
		return cmd
	}
	if err := store.ApplyCommand(ctx, label()); err != nil {
		t.Fatal(err)
	}
	replaceWithAnotherRepository(t, main, "notes/kept.txt", time.Now())
	if err := store.ApplyCommand(ctx, label()); err != nil {
		t.Fatalf("the replay gave %v", err)
	}
	if record, _, _ := store.Record(folderID); len(record.Roots) != 0 {
		t.Fatalf("the replay bound an unbound record to %v", record.Roots)
	}
}
