package actions

import (
	"io/fs"
	"os"

	"golang.org/x/sys/windows"
)

const lockBusy = windows.ERROR_LOCK_VIOLATION

func lockFile(file *os.File, try bool) error {
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if try {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	return windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 1, 0, &windows.Overlapped{})
}

// Windows FileInfo exposes the logical file size.
func storedSize(info fs.FileInfo) int64 { return info.Size() }
