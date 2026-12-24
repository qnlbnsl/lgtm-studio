//go:build unix

package folders

import (
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sys/unix"
)

// Issue 1685, point 1: every entry of the object folder is classified by its own status. A
// file system that lists entries without their type must not let a link, a pipe or a device
// through. The test machine's file systems report the type, so these cases hold before and
// after the change; the change removes the reliance on the listed type.
func TestCheckoutObjectFolderEntriesClassified(t *testing.T) {
	t.Parallel()
	notReadable := linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE
	for _, tc := range []struct {
		name  string
		plant func(t *testing.T, objects, outside string)
	}{
		{"a pipe among loose objects", func(t *testing.T, objects, _ string) {
			if err := unix.Mkfifo(filepath.Join(objects, "info", "pipe"), 0o600); err != nil {
				t.Fatal("make the pipe")
			}
		}},
		{"a link to a pack outside the checkout", func(t *testing.T, objects, outside string) {
			target := filepath.Join(outside, "outside.pack")
			if err := os.WriteFile(target, []byte("pack"), 0o600); err != nil {
				t.Fatal("write the outside pack")
			}
			if err := os.Symlink(target, filepath.Join(objects, "pack", "linked.pack")); err != nil {
				t.Fatal("link the outside pack")
			}
		}},
	} {
		t.Run("refuses "+tc.name, func(t *testing.T) {
			t.Parallel()
			f := newCheckoutFixture(t)
			root := f.repo(t, "checkout", "main")
			f.commit(t, root, "root")
			outside := filepath.Join(f.base, "outside")
			makeCheckoutDir(t, outside)
			objects := filepath.Join(root, ".git", "objects")
			for _, dir := range []string{"info", "pack"} {
				if err := os.MkdirAll(filepath.Join(objects, dir), 0o700); err != nil {
					t.Fatal("make the object folder's subfolder")
				}
			}
			tc.plant(t, objects, outside)
			checkoutRefusal(t, root, f.home, notReadable)
		})
	}
}
