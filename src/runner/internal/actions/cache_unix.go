//go:build !windows

package actions

import (
	"errors"
	"io/fs"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const lockBusy = unix.EWOULDBLOCK

func lockFile(file *os.File, try bool) error {
	mode := unix.LOCK_EX
	if try {
		mode |= unix.LOCK_NB
	}
	for {
		err := unix.Flock(int(file.Fd()), mode)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

func storedSize(info fs.FileInfo) int64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return max(info.Size(), stat.Blocks*512)
	}
	return info.Size()
}
