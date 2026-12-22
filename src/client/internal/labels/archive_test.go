package labels_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/labels"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// age sets the last change of a file to now minus days.
func age(t *testing.T, path string, now time.Time, days int) {
	t.Helper()
	when := now.Add(-time.Duration(days) * 24 * time.Hour)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// TestScratchFilesAgeOut checks the rule "A scratch file is archived and then deleted": a scratch
// file of any worktree of the repository whose last change is 7 days old moves to the archive under
// its path, a younger one stays, an archived file whose last change is 30 days old is deleted, and a
// link inside a scratch folder is never followed.
func TestScratchFilesAgeOut(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, worktree := repository(t)
	state := t.TempDir()
	store := labels.Open(state)
	if err := apply(ctx, t, store, main, command(1, scratch("scratch"), scratch("draft.md"))); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	old := filepath.Join(worktree, "scratch", "deep", "old.txt")
	young := filepath.Join(worktree, "scratch", "young.txt")
	draft := filepath.Join(main, "draft.md")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	writeFile(t, old, "old\n")
	writeFile(t, young, "young\n")
	writeFile(t, draft, "draft\n")
	writeFile(t, outside, "outside\n")
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(worktree, "scratch", "away")); err != nil {
		t.Fatal(err)
	}
	age(t, old, now, 8)
	age(t, young, now, 3)
	age(t, draft, now, 7)
	age(t, outside, now, 40)

	if err := store.Sweep(ctx, now); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	archive := labels.ArchiveFolder(state, folderID)
	archivedOld := filepath.Join(archive, "scratch", "deep", "old.txt")
	if exists(old) || !exists(archivedOld) {
		t.Fatalf("the 8 days old file: in place %v, archived %v; want it archived", exists(old), exists(archivedOld))
	}
	if info, err := os.Stat(archivedOld); err != nil || !info.ModTime().Equal(now.Add(-8*24*time.Hour)) {
		t.Fatalf("the archived file lost its last change: %v, %v", info, err)
	}
	if !exists(filepath.Join(archive, "draft.md")) || exists(draft) {
		t.Fatalf("the 7 days old file of the main checkout was not archived")
	}
	if !exists(young) || exists(filepath.Join(archive, "scratch", "young.txt")) {
		t.Fatalf("the 3 days old file moved")
	}
	if !exists(outside) {
		t.Fatalf("the sweep followed a link out of the checkout")
	}

	listed, err := store.ListArchive(ctx, main, folderTarget(t, main))
	if err != nil {
		t.Fatalf("ListArchive: %v", err)
	}
	if len(listed) != 2 || listed[0].GetPath() != "draft.md" || listed[1].GetPath() != "scratch/deep/old.txt" ||
		listed[1].GetSize() != 4 || !listed[1].GetChangedAt().AsTime().Equal(now.Add(-8*24*time.Hour)) {
		t.Fatalf("ListArchive = %v", listed)
	}

	// 30 days after its last change, the archived file is deleted.
	if err := store.Sweep(ctx, now.Add(22*24*time.Hour)); err != nil {
		t.Fatalf("second Sweep: %v", err)
	}
	if exists(archivedOld) || !exists(filepath.Join(archive, "draft.md")) {
		t.Fatalf("after 30 days: old archived %v, draft archived %v; want the old one deleted", exists(archivedOld), exists(filepath.Join(archive, "draft.md")))
	}
}

// TestRestoreArchived checks "Restore": an archived file moves back to its path in the main checkout
// when that path is free, a taken path is refused, and an unknown file is not found.
func TestRestoreArchived(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, worktree := repository(t)
	state := t.TempDir()
	store := labels.Open(state)
	if err := apply(ctx, t, store, main, command(1, scratch("scratch"))); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	file := filepath.Join(worktree, "scratch", "a.txt")
	writeFile(t, file, "kept\n")
	age(t, file, now, 9)
	if err := store.Sweep(ctx, now); err != nil {
		t.Fatal(err)
	}
	if listed, err := store.ListArchive(ctx, main, folderTarget(t, main)); err != nil || len(listed) != 1 {
		t.Fatalf("ListArchive = %v, %v", listed, err)
	}
	// The archive belongs to the attached folder, so another checkout of the repository names none.
	if _, err := store.ListArchive(ctx, worktree, folderTarget(t, main)); !isKind(err, linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED) {
		t.Fatalf("ListArchive at the worktree = %v, want FOLDER_CHANGED", err)
	}
	taken := filepath.Join(main, "scratch", "a.txt")
	writeFile(t, taken, "taken\n")
	if err := store.RestoreArchived(ctx, main, "scratch/a.txt", folderTarget(t, main)); !isKind(err, linkv1.CallErrorKind_CALL_ERROR_KIND_EXISTS) {
		t.Fatalf("Restore onto a taken path = %v, want EXISTS", err)
	}
	if err := os.Remove(taken); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Dir(taken)); err != nil {
		t.Fatal(err)
	}
	if err := store.RestoreArchived(ctx, main, "scratch/a.txt", folderTarget(t, main)); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if data, err := os.ReadFile(taken); err != nil || string(data) != "kept\n" {
		t.Fatalf("restored file = %q, %v", data, err)
	}
	if listed, _ := store.ListArchive(ctx, main, folderTarget(t, main)); len(listed) != 0 {
		t.Fatalf("the archive still lists %v", listed)
	}
	if err := store.RestoreArchived(ctx, main, "scratch/a.txt", folderTarget(t, main)); !isKind(err, linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND) {
		t.Fatalf("Restore of a file that is not archived = %v, want NOT_FOUND", err)
	}
	if err := store.RestoreArchived(ctx, main, "../a.txt", folderTarget(t, main)); !isKind(err, linkv1.CallErrorKind_CALL_ERROR_KIND_OUTSIDE) {
		t.Fatalf("Restore of a path that leaves = %v, want OUTSIDE", err)
	}
}

func isKind(err error, kind linkv1.CallErrorKind) bool {
	var refusal interface{ CallError() *linkv1.CallError }
	return errors.As(err, &refusal) && refusal.CallError().GetKind() == kind
}

// TestAnArchiveEntryIsNeverOverwritten is the third finding of the narrow look at the scratch sweep
// (issue 2033): the main checkout and a linked worktree hold different old files at the same scratch
// path. One sweep archives one of them, and the other stays in its checkout instead of replacing the
// archived one. Nothing is lost.
func TestAnArchiveEntryIsNeverOverwritten(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	main, worktree := repository(t)
	state := t.TempDir()
	store := labels.Open(state)
	if err := apply(ctx, t, store, main, command(1, scratch("notes"))); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	drafts := map[string]string{
		filepath.Join(main, "notes", "draft.txt"):     "the main checkout's draft\n",
		filepath.Join(worktree, "notes", "draft.txt"): "the worktree's draft\n",
	}
	for path, text := range drafts {
		writeFile(t, path, text)
		age(t, path, now, 8)
	}
	if err := store.Sweep(ctx, now); err != nil {
		t.Fatalf("Sweep: %v", err)
	}
	archived, err := os.ReadFile(filepath.Join(labels.ArchiveFolder(state, folderID), "notes", "draft.txt"))
	if err != nil {
		t.Fatalf("no draft was archived: %v", err)
	}
	var kept []string
	for path, text := range drafts {
		if data, err := os.ReadFile(path); err == nil {
			if string(data) != text {
				t.Fatalf("the draft at %s changed", path)
			}
			kept = append(kept, text)
		}
	}
	if len(kept) != 1 || kept[0] == string(archived) {
		t.Fatalf("the sweep kept %q and archived %q, want one draft in each place", kept, archived)
	}
}
