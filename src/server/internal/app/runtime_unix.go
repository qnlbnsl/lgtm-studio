//go:build unix

package app

import (
	"os"
	"syscall"
)

func makeWorkspace(path string) error { return os.MkdirAll(path, 0700) }

func privateWorkspace(_ string, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && info.Mode().Perm()&0077 == 0
}
