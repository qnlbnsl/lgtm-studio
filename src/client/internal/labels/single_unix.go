//go:build !windows

package labels

import (
	"os"
	"syscall"
)

// SingleFile rejects special files and aliases that could expose the same contents by another name.
func SingleFile(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && stat.Nlink == 1
}
