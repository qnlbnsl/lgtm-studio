//go:build !windows

package link

import (
	"os"

	"golang.org/x/sys/unix"
)

// prepareRepositoryRoot creates a missing root privately. An existing directory must be owned
// by the client user, accessible to that user, and within the allowed permissions for this root.
func prepareRepositoryRoot(defaultRoot string, allowed os.FileMode) string {
	if err := os.MkdirAll(defaultRoot, 0o700); err != nil {
		return ""
	}
	var stat unix.Stat_t
	if unix.Lstat(defaultRoot, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR ||
		int(stat.Uid) != os.Geteuid() {
		return ""
	}
	mode := os.FileMode(stat.Mode).Perm()
	if mode&0o700 != 0o700 || mode&^allowed != 0 {
		return ""
	}
	return defaultRoot
}
