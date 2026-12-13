//go:build !windows

package config

import (
	"os"
	"syscall"
)

func protectedPassword(f *os.File, info os.FileInfo) bool {
	if info.Mode().Perm()&0o027 != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (stat.Uid != uint32(os.Geteuid()) && stat.Gid != uint32(os.Getegid())) {
		return false
	}
	return true
}
