package folders

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
)

func outsideAccessTime(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return time.Unix(0, info.Sys().(*syscall.Win32FileAttributeData).LastAccessTime.Nanoseconds())
}

func TestWindowsContainedPaths(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	for _, path := range []string{base + "\\..\\outside", base + "\\CON", base + "\\file:stream", base + "\\file.", base + "\\folder \\file"} {
		if file, err := openFolderFile(t.Context(), []string{base}, path); err == nil || errors.Is(err, fs.ErrNotExist) {
			if file != nil {
				_ = file.Close()
			}
			t.Errorf("unsafe path was accepted as a normal path: %q", path)
		}
	}
	for _, name := range []string{"NUL", "aux", "CON.log", "COM1", "worktrees.", "x."} {
		if validRepositoryName(name) {
			t.Errorf("accepted %q", name)
		}
	}
	for _, path := range []string{"C:project", "\\\\?\\C:\\project", "\\\\server\\share", "\\\\.\\pipe\\named", "C:\\file:stream"} {
		if localDrive(path) {
			t.Errorf("accepted non-local path %q", path)
		}
	}
	if _, ok := expandFolderPath("~/../escape", base); ok {
		t.Error("a home-relative traversal was accepted")
	}
	if validCloneLink("C:/local") || validCloneLink("D:\\local") {
		t.Error("accepted a drive as a remote")
	}
}

func TestWindowsReparsePointRefused(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "config"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "redirect")
	if err := os.Symlink(other, link); err != nil {
		if errors.Is(err, syscall.ERROR_PRIVILEGE_NOT_HELD) {
			t.Skip("directory symlinks require developer mode or permission")
		}
		t.Fatal(err)
	}
	if f, err := openFolderFile(t.Context(), []string{base}, filepath.Join(link, "config")); err == nil {
		_ = f.Close()
		t.Fatal("followed a reparse point")
	}
}

func TestWindowsPrivatePublication(t *testing.T) {
	t.Parallel()
	root, _, err := OpenRepositoryRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	fd := int(root.Fd())
	stage, name, err := makeRepositoryStage(t.Context(), fd, 128, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	info, err := stage.Stat()
	if err != nil || !platform.Private(stage, info) {
		t.Fatal("stage is not private")
	}
	if err := os.Mkdir(filepath.Join(root.Name(), "taken"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := publishStage(fd, name, "taken", stage); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("collision: %v", err)
	}
	if err := publishStage(fd, name, "free", stage); err != nil {
		t.Fatal(err)
	}
	if !repositoryEntryMatches(fd, "free", stage) || repositoryEntryMatches(fd, name, stage) {
		t.Fatal("published identity differs")
	}
	if !retireRepositoryStage(fd, "free", stage) {
		t.Fatal("failed to retire the held stage")
	}
}

func TestWindowsCheckoutStatusAndIdentity(t *testing.T) {
	// Serial. This case changes the process environment.
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	dir := filepath.Join(root, "nested")
	makeCheckoutDir(t, dir)
	file := filepath.Join(dir, "tracked")
	writeCheckoutFile(t, file, []byte("content"), 0600)
	f.gitCommand(t, root, "add", "nested/tracked")
	f.commit(t, root, "initial")
	checkStatusClean(t, f, root, true)
	held, _, err := openReserved(t.Context(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Dir.Close()
	saved := held.GitIdentity()
	if saved == nil || saved.Git.Inode == 0 || !saved.matches(*held.start, true) {
		t.Fatal("missing directory identity")
	}
	writeCheckoutFile(t, file, []byte("changed"), 0600)
	checkStatusClean(t, f, root, false)
}
