//go:build unix

package store

import (
	"os"
	"strconv"
	"syscall"
)

func localFileID(info os.FileInfo) string {
	stat := info.Sys().(*syscall.Stat_t)
	// A remount can assign a different device number to the same file.
	return strconv.FormatUint(uint64(stat.Ino), 10)
}
