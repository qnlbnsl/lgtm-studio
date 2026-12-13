//go:build !windows

package actions

import (
	"os"
	"syscall"
)

// Refuse a trailing symlink or a blocking FIFO substituted after Lstat.
const workflowReadFlags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
