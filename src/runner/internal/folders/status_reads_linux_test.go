package folders

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// watchFolderReads watches the given folders for files that any process opens or reads in
// them, and returns a function that says how many such events arrived.
func watchFolderReads(t *testing.T, folders ...string) func() int {
	t.Helper()
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatal("could not start a watch of file reads")
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	for _, folder := range folders {
		if _, err := unix.InotifyAddWatch(fd, folder, unix.IN_OPEN|unix.IN_ACCESS); err != nil {
			t.Fatal("could not watch a folder for reads")
		}
	}
	return func() int {
		events := 0
		buf := make([]byte, 64<<10)
		for {
			n, err := unix.Read(fd, buf)
			if n <= 0 || err != nil {
				return events
			}
			for offset := 0; offset+unix.SizeofInotifyEvent <= n; {
				length := int(binary.NativeEndian.Uint32(buf[offset+12:]))
				events++
				offset += unix.SizeofInotifyEvent + length
			}
		}
	}
}

func fixtureStatusPaths(root string) checkoutPaths {
	gitDir := filepath.Join(root, ".git")
	return checkoutPaths{root: root, gitDir: gitDir, commonDir: gitDir, indexPath: filepath.Join(gitDir, "index")}
}

// TestPrivateStatusReadsNothingOutside covers points 1 and 2 of issue 1691: while the client
// reads a checkout's status, Git opens no submodule's Git folder before the client checked
// that submodule, and reads no attribute file through a folder that leads elsewhere.
func TestPrivateStatusReadsNothingOutside(t *testing.T) {
	t.Parallel()
	t.Run("the parent's status leaves the submodule's Git folder unread", func(t *testing.T) {
		t.Parallel()
		f, root, _ := statusSubmodule(t)
		childGit := filepath.Join(f.base, "child-metadata")
		reads := watchFolderReads(t, childGit, filepath.Join(childGit, "refs", "heads"))
		_, children, err := privateCheckoutStatus(t.Context(), fixtureStatusPaths(root), "")
		if err != nil || len(children) != 1 {
			t.Fatalf("got %d submodules and error %v, want the one submodule and no error", len(children), err)
		}
		if n := reads(); n != 0 {
			t.Errorf("the parent's status read %d times in the submodule's Git folder, want none", n)
		}
	})

	t.Run("the filter check reads no attributes through a folder link", func(t *testing.T) {
		t.Parallel()
		f, root, _ := statusCheckout(t)
		makeCheckoutDir(t, filepath.Join(root, "dir"))
		writeCheckoutFile(t, filepath.Join(root, "dir", "file"), []byte("file\n"), 0o600)
		f.gitCommand(t, root, "add", "dir/file")
		f.commit(t, root, "add a folder")
		f.gitCommand(t, root, "config", "--local", "filter.fixture.clean", "cat")
		outside := filepath.Join(f.base, "outside")
		makeCheckoutDir(t, outside)
		writeCheckoutFile(t, filepath.Join(outside, ".gitattributes"), []byte("* -text\n"), 0o600)
		writeCheckoutFile(t, filepath.Join(outside, "file"), []byte("file\n"), 0o600)
		if err := os.RemoveAll(filepath.Join(root, "dir")); err != nil {
			t.Fatal("could not remove the tracked folder")
		}
		linkCheckoutPath(t, outside, filepath.Join(root, "dir"))
		reads := watchFolderReads(t, outside)
		clean, _, err := privateCheckoutStatus(t.Context(), fixtureStatusPaths(root), "")
		if err != nil || clean {
			t.Fatalf("got clean %t and error %v, want a checkout that is not clean", clean, err)
		}
		if n := reads(); n != 0 {
			t.Errorf("the status read %d times in the folder that the link leads to, want none", n)
		}
	})

	t.Run("a nested attribute file still selects a filter", func(t *testing.T) {
		t.Parallel()
		f, root, _ := statusCheckout(t)
		makeCheckoutDir(t, filepath.Join(root, "dir"))
		writeCheckoutFile(t, filepath.Join(root, "dir", "file"), []byte("file\n"), 0o600)
		writeCheckoutFile(t, filepath.Join(root, "dir", ".gitattributes"), []byte("file filter=fixture\n"), 0o600)
		f.gitCommand(t, root, "add", "dir")
		f.commit(t, root, "add a filtered file")
		f.gitCommand(t, root, "config", "--local", "filter.fixture.clean", "cat")
		if _, _, err := privateCheckoutStatus(t.Context(), fixtureStatusPaths(root), ""); err == nil {
			t.Error("a filter that a nested attribute file selects was accepted, want the status refused")
		}
	})
}
