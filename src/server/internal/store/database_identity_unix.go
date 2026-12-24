//go:build unix

package store

import (
	"fmt"
	"os"
	"syscall"
)

func localFileID(info os.FileInfo) string {
	stat := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
}
