//go:build !windows

package sandbox

import (
	"golang.org/x/sys/unix"
	"os"
)

// openFolder opens a folder for a mount from its descriptor. The last component must not be a link.
func openFolder(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}
