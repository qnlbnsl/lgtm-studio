//go:build linux || darwin

package diagnostics

import (
	"errors"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const noFollow = syscall.O_NOFOLLOW
const noBlock = syscall.O_NONBLOCK

func privateOwner(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}

// openSafeAppend pins each parent before opening its child. O_NOFOLLOW applies
// to every path component, including substitutions after the envelope check.
func openSafeAppend(root *os.Root, path string) (*os.File, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	dir, err := root.OpenFile(".", flags, 0)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(path, string(os.PathSeparator))
	for _, part := range parts[:len(parts)-1] {
		fd, e := unix.Openat(int(dir.Fd()), part, flags, 0)
		dir.Close()
		if e != nil {
			return nil, e
		}
		dir = os.NewFile(uintptr(fd), part)
		info, e := dir.Stat()
		if e != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 || !privateOwner(info) {
			dir.Close()
			return nil, errors.New("unsafe collector directory")
		}
	}
	defer dir.Close()
	fd, err := unix.Openat(int(dir.Fd()), parts[len(parts)-1], unix.O_WRONLY|unix.O_CREAT|unix.O_APPEND|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || !privateOwner(info) {
		file.Close()
		return nil, errors.New("unsafe collector file")
	}
	return file, nil
}
