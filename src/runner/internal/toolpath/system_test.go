package toolpath

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestTrustedSystemFoldersAreOwnedByRoot(t *testing.T) {
	t.Parallel()
	for _, dir := range SystemFolders() {
		if !slices.Contains(systemFolders, dir) {
			t.Errorf("%s is not a system folder", dir)
		}
		if !walkTrusted(dir, rootPolicy) || strings.Contains(dir, "..") {
			t.Errorf("%s does not pass the check of the system folders", dir)
		}
	}
	if os.Geteuid() != 0 && walkTrusted(t.TempDir(), rootPolicy) {
		t.Error("a folder of this user passes the check of the system folders")
	}
}
