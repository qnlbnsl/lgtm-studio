//go:build linux || darwin

package agents

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func putPromotionFile(t *testing.T, dir, path string, data []byte, mode os.FileMode) {
	t.Helper()
	name := filepath.Join(dir, path)
	if mode == 0 {
		if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, data, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(name, mode); err != nil {
		t.Fatal(err)
	}
}

func promotionTree(t *testing.T) (worktreeFixture, string, []promotionEdit) {
	t.Helper()
	f := newWorktreeFixture(t)
	edits := []promotionEdit{
		{Path: "script", BeforeMode: 0o644, Before: []byte("old\n"), AfterMode: 0o755, After: []byte("new\n")},
		{Path: "gone", BeforeMode: 0o644, Before: []byte{0, 1, 2}},
		{Path: "new/folder/file", AfterMode: 0o640, After: []byte{0, 3, 4}},
		{Path: "empty", AfterMode: 0o600},
		{Path: "literal [1]*", BeforeMode: 0o644, Before: []byte("text"), AfterMode: 0o644, After: []byte("changed")},
	}
	for _, edit := range edits {
		putPromotionFile(t, f.lead, edit.Path, edit.Before, edit.BeforeMode)
	}
	putPromotionFile(t, f.lead, "owner", []byte("base"), 0o644)
	putPromotionFile(t, f.lead, "literal 1", []byte("base"), 0o644)
	f.run(t, f.lead, "add", ".")
	f.commit(t, "base")
	target := filepath.Join(f.workspace, "project")
	f.run(t, f.lead, "worktree", "add", "--quiet", "-b", "project", target)
	for _, edit := range edits {
		putPromotionFile(t, f.lead, edit.Path, edit.After, edit.AfterMode)
	}
	return f, target, edits
}

func requirePromotionImage(t *testing.T, dir, path string, data []byte, mode os.FileMode) {
	t.Helper()
	name := filepath.Join(dir, path)
	info, err := os.Lstat(name)
	if mode == 0 && errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != mode {
		t.Fatalf("%s: want mode %o, got %v, err %v", path, mode, info, err)
	}
	got, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("%s: bytes differ, err %v", path, err)
	}
}

func TestPromotionFilesTransferAndReplay(t *testing.T) {
	t.Parallel()
	f, target, edits := promotionTree(t)
	ctx := t.Context()
	putPromotionFile(t, f.lead, "owner", []byte("staged"), 0o644)
	f.run(t, f.lead, "add", "owner")
	putPromotionFile(t, f.lead, "owner", []byte("unstaged"), 0o644)
	putPromotionFile(t, f.lead, "literal 1", []byte("unrelated"), 0o644)
	putPromotionFile(t, f.lead, "new/folder/other", []byte("other chat"), 0o600)
	if err := checkPromotionSource(ctx, f.lead, edits); err != nil {
		t.Fatal(err)
	}
	// A retry sees one file left by an interrupted attempt.
	putPromotionFile(t, target, edits[0].Path, edits[0].After, edits[0].AfterMode)
	for range 2 {
		if err := stagePromotion(ctx, f.lead, target, edits); err != nil {
			t.Fatal(err)
		}
		for _, edit := range edits {
			requirePromotionImage(t, f.lead, edit.Path, edit.After, edit.AfterMode)
			requirePromotionImage(t, target, edit.Path, edit.After, edit.AfterMode)
		}
	}
	putPromotionFile(t, f.lead, edits[0].Path, edits[0].Before, edits[0].BeforeMode)
	for range 2 {
		if err := finishPromotion(ctx, f.lead, target, edits); err != nil {
			t.Fatal(err)
		}
		for _, edit := range edits {
			requirePromotionImage(t, f.lead, edit.Path, edit.Before, edit.BeforeMode)
			requirePromotionImage(t, target, edit.Path, edit.After, edit.AfterMode)
		}
	}
	requirePromotionImage(t, f.lead, "owner", []byte("unstaged"), 0o644)
	requirePromotionImage(t, f.lead, "literal 1", []byte("unrelated"), 0o644)
	requirePromotionImage(t, f.lead, "new/folder/other", []byte("other chat"), 0o600)
	requirePromotionImage(t, target, "new/folder/other", nil, 0)
	if got := f.run(t, f.lead, "show", ":owner"); got != "staged" {
		t.Fatalf("the unrelated index entry changed to %q", got)
	}
	if got := f.run(t, target, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("the project index changed: %q", got)
	}
	if got := f.run(t, f.lead, "status", "--porcelain", "--untracked-files=all"); strings.Contains(got, ".lgtm-promotion") {
		t.Fatalf("temporary files remain: %s", got)
	}
}

func TestPromotionFilesPreflightConflicts(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{
		"owner", "permissions", "staged", "assumed", "head", "ignored", "target",
		"target staged", "target head", "hard link", "link", "nested", "wrong project",
	} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			f, target, edits := promotionTree(t)
			ctx := t.Context()
			switch reason {
			case "owner":
				putPromotionFile(t, f.lead, "empty", []byte("owner"), 0o600)
			case "permissions":
				putPromotionFile(t, f.lead, "empty", nil, 0o644)
			case "staged":
				f.run(t, f.lead, "add", "empty")
			case "assumed":
				f.run(t, f.lead, "update-index", "--assume-unchanged", "gone")
			case "head":
				f.run(t, f.lead, "add", "gone")
				f.commit(t, "source moved")
			case "ignored":
				putPromotionFile(t, f.lead, ".gitignore", []byte("empty\n"), 0o644)
			case "target":
				putPromotionFile(t, target, "empty", []byte("unrelated"), 0o644)
			case "target staged", "target head":
				f.run(t, target, "update-index", "--force-remove", "gone")
				if reason == "target head" {
					f.run(t, target, "commit", "-m", "target moved")
				}
			case "hard link":
				if err := os.Link(filepath.Join(f.lead, "empty"), filepath.Join(f.lead, "owner-link")); err != nil {
					t.Fatal(err)
				}
			case "link":
				if err := os.Symlink(f.lead, filepath.Join(target, "new")); err != nil {
					t.Fatal(err)
				}
			case "nested":
				putPromotionFile(t, target, "new/.git", []byte("nested"), 0o600)
			case "wrong project":
				target = newWorktreeFixture(t).lead
			}
			if err := stagePromotion(ctx, f.lead, target, edits); !errors.Is(err, errPromotionConflict) {
				t.Fatalf("want a conflict, got %v", err)
			}
			requirePromotionImage(t, f.lead, edits[0].Path, edits[0].After, edits[0].AfterMode)
			if reason != "wrong project" {
				if got, err := os.ReadFile(filepath.Join(target, "script")); err != nil || !bytes.Equal(got, edits[0].Before) {
					t.Fatal("wrote to the first path before finding a conflict")
				}
			}
		})
	}
}

func TestPromotionFilesSHA256ModeChange(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	f.lead = filepath.Join(filepath.Dir(f.lead), "sha256")
	if err := os.Mkdir(f.lead, 0o700); err != nil {
		t.Fatal(err)
	}
	f.run(t, f.lead, "init", "--quiet", "--object-format=sha256", "--initial-branch=main")
	data := []byte("same bytes\n")
	edit := promotionEdit{Path: "dir/tool", BeforeMode: 0o644, AfterMode: 0o755, Before: data, After: data}
	putPromotionFile(t, f.lead, edit.Path, edit.Before, edit.BeforeMode)
	f.run(t, f.lead, "add", ".")
	f.commit(t, "initial permissions")
	target := filepath.Join(f.workspace, "sha256-project")
	f.run(t, f.lead, "worktree", "add", "--quiet", "-b", "project", target)
	putPromotionFile(t, f.lead, edit.Path, edit.After, edit.AfterMode)
	if err := stagePromotion(t.Context(), f.lead, target, []promotionEdit{edit}); err != nil {
		t.Fatal(err)
	}
	if err := finishPromotion(t.Context(), f.lead, target, []promotionEdit{edit}); err != nil {
		t.Fatal(err)
	}
	requirePromotionImage(t, f.lead, edit.Path, edit.Before, edit.BeforeMode)
	requirePromotionImage(t, target, edit.Path, edit.After, edit.AfterMode)
}

func TestPromotionFilesLateConflict(t *testing.T) {
	t.Parallel()
	for _, side := range []string{"source", "target"} {
		t.Run(side, func(t *testing.T) {
			t.Parallel()
			f, target, edits := promotionTree(t)
			ctx := t.Context()
			if err := stagePromotion(ctx, f.lead, target, edits); err != nil {
				t.Fatal(err)
			}
			changed := f.lead
			if side == "target" {
				changed = target
			}
			putPromotionFile(t, changed, "empty", []byte("late"), 0o600)
			if err := finishPromotion(ctx, f.lead, target, edits); !errors.Is(err, errPromotionConflict) {
				t.Fatalf("want a conflict, got %v", err)
			}
			requirePromotionImage(t, changed, "empty", []byte("late"), 0o600)
			requirePromotionImage(t, f.lead, edits[0].Path, edits[0].After, edits[0].AfterMode)
			putPromotionFile(t, changed, "empty", nil, 0o600)
			if err := finishPromotion(ctx, f.lead, target, edits); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPromotionFilesPublicationRace(t *testing.T) {
	t.Parallel()
	root, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, edit := range []promotionEdit{
		{Path: "replace", BeforeMode: 0o644, Before: []byte("initial"), AfterMode: 0o644, After: []byte("changed")},
		{Path: "remove", BeforeMode: 0o644, Before: []byte("initial")},
		{Path: "create", AfterMode: 0o644, After: []byte("changed")},
	} {
		putPromotionFile(t, root.Name(), edit.Path, []byte("concurrent"), 0o644)
		if err := edit.publish(root); err == nil {
			t.Fatal("publication accepted a concurrent replacement")
		}
		requirePromotionImage(t, root.Name(), edit.Path, []byte("concurrent"), 0o644)
	}
}

func TestPromotionFilesRejectInvalidRecords(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"", ".", "./x", "../other", "dir//x", "/absolute", ".Git/index", "a/.git", "a/../b", "a\x00b", "x\ny", "a\\b"} {
		if validPromotionPath(path) {
			t.Fatalf("accepted %q", path)
		}
	}
	for _, edits := range [][]promotionEdit{
		{{Path: "a"}, {Path: "a"}},
		{{Path: "a"}, {Path: "A/b"}},
		{{Path: "a", AfterMode: os.ModeSymlink}},
		{{Path: "a", Before: []byte("absent")}},
	} {
		if validPromotionEdits(edits) {
			t.Fatalf("accepted %v", edits)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := finishPromotion(ctx, "", "", nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
