//go:build !windows

package agents

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func openGuardPrivateFile(path string, flags int) (*os.File, error) {
	fd, err := unix.Open(path, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	if guardFileOpened != nil {
		guardFileOpened(path)
	}
	// One observation of the file decides both answers. A second one could
	// meet a rename that the first one did not.
	var stat unix.Stat_t
	err = unix.Fstat(fd, &stat)
	if err != nil || !guardPrivateFileStat(stat) {
		_ = unix.Close(fd)
		if err == nil && stat.Nlink == 0 {
			return nil, errGuardFileReplaced
		}
		return nil, errGuardJournal
	}
	return os.NewFile(uintptr(fd), path), nil
}

// guardFileOpened runs between the open of a private file and its check. Only tests set it, to
// replace the file at that moment.
var guardFileOpened func(path string)

func isGuardPrivateFile(fd int) bool {
	var stat unix.Stat_t
	return unix.Fstat(fd, &stat) == nil && guardPrivateFileStat(stat)
}

func guardPrivateFileStat(stat unix.Stat_t) bool {
	return stat.Mode&unix.S_IFMT == unix.S_IFREG && stat.Mode&0o777 == 0o600 && stat.Nlink == 1 &&
		int(stat.Uid) == os.Geteuid()
}

func validGuardLease(path string, lease *os.File) bool {
	other, err := openGuardPrivateFile(path+".lease", os.O_RDWR)
	if err != nil {
		return false
	}
	defer other.Close()
	held, err := lease.Stat()
	named, namedErr := other.Stat()
	if err != nil || namedErr != nil || !os.SameFile(held, named) {
		return false
	}
	err = unix.Flock(int(other.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	return errors.Is(err, unix.EWOULDBLOCK) && unix.Flock(int(lease.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil
}
