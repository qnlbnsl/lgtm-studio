//go:build unix

package vault

import (
	"os"
	"syscall"
)

const localReadFlags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK

func makeLocalDir(path string) error { return os.Mkdir(path, 0o700) }

func privateLocalDir(_ string, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && info.Mode().Perm()&0o077 == 0
}

func privateLocalFile(_ *os.File, info os.FileInfo) bool {
	return privateLocalDir("", info)
}
