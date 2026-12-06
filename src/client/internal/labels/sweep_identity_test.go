package labels_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/labels"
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
// for the folder that comes back. A record kept before the record held roots takes the roots of
// its checkout at the first sweep, and is refused the same way afterwards.
func TestSweepSkipsAnotherRepositoryAtTheSavedPath(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		apply  func(t *testing.T, store *labels.Store, main string)
		sweeps int
	}{
		{"labels from a command with the target's roots", func(t *testing.T, store *labels.Store, main string) {
			cmd := command(1, scratch("notes"))
			cmd.CheckoutPath = main
			cmd.FolderTarget = attachedTarget(firstCommitForTest(t, main))
			if err := store.ApplyCommand(ctx, cmd); err != nil {
				t.Fatal(err)
			}
		}, 0},
		{"labels kept without roots", func(t *testing.T, store *labels.Store, main string) {
			if err := store.Apply(ctx, main, command(1, scratch("notes"))); err != nil {
				t.Fatal(err)
			}
		}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			main, _ := repository(t)
			state := t.TempDir()
			store := labels.Open(state)
			tc.apply(t, store, main)
			for range tc.sweeps {
				if err := store.Sweep(ctx, now); err != nil {
					t.Fatal(err)
				}
			}
			saved := attachedTarget(firstCommitForTest(t, main))
			only := replaceWithAnotherRepository(t, main, "notes/kept.txt", now)

			again := command(1, scratch("notes"))
			again.CheckoutPath = main
			again.FolderTarget = saved
			if err := store.ApplyCommand(ctx, again); err == nil {
				t.Fatal("the label command for the saved repository was accepted by another repository")
			}
			for _, when := range []time.Time{now, now.Add(31 * 24 * time.Hour)} {
				if err := store.Sweep(ctx, when); err != nil {
					t.Fatalf("Sweep: %v", err)
				}
			}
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
		})
	}
}
