//go:build !windows

package vault

import (
	"os"
	"syscall"
)

func validCredentialFile(f *os.File, info os.FileInfo) bool {
	if mode := info.Mode(); mode&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 ||
		(mode.Perm() != 0o400 && mode.Perm() != 0o600) {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return false
	}
	return true
}
