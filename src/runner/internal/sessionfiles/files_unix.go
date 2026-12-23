//go:build !windows

package sessionfiles

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/sessionbackup"
	"golang.org/x/sys/unix"
)

// Open each component relative to the held parent. An agent can change its home
// while we inspect it, including between listing and opening a session.
func directory(parent *os.File, name string, create bool) (*os.File, error) {
	if !fs.ValidPath(name) || strings.Contains(name, "/") || name == "." {
		return nil, errFile
	}
	if create {
		if err := unix.Mkdirat(int(parent.Fd()), name, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
			return nil, err
		}
	}
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func readFile(parent *os.File, name string) ([]byte, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Size < 1 || st.Size > sessionbackup.MaxBytes {
		return nil, errFile
	}
	data, err := io.ReadAll(io.LimitReader(file, st.Size))
	if err != nil || int64(len(data)) != st.Size {
		return nil, errFile
	}
	var after unix.Stat_t
	if unix.Fstat(fd, &after) != nil || after.Nlink != 1 || st.Size != after.Size || st.Mtim != after.Mtim {
		return nil, errFile
	}
	return data, nil
}

func syncDirectory(dir *os.File) error { return dir.Sync() }

func writeNew(dir *os.File, temp, name string, data []byte) error {
	fd := int(dir.Fd())
	f, err := unix.Openat(fd, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if temp != "" {
			_ = unix.Unlinkat(fd, temp, 0)
		}
	}()
	file := os.NewFile(uintptr(f), temp)
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = unix.Linkat(fd, temp, fd, name, 0); err != nil {
		return err
	}
	// Persist the single-link state. Snapshot rejects hard-linked files.
	if err = unix.Unlinkat(fd, temp, 0); err != nil {
		return err
	}
	temp = ""
	return dir.Sync()
}
