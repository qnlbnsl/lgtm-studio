//go:build !windows

package platform

import (
	"errors"
	"os"
	"syscall"
)

const Nonblock = syscall.O_NONBLOCK
const Directory = syscall.O_DIRECTORY

func Open(path string, flags int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(path, flags|syscall.O_NOFOLLOW|Nonblock, perm)
}

func Owned(_ *os.File, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}

func Private(f *os.File, info os.FileInfo) bool {
	return info.Mode().Perm()&0o077 == 0 && Owned(f, info)
}

func PrivatePath(_ string, info os.FileInfo) bool { return Private(nil, info) }

func Mkdir(path string) error { return os.Mkdir(path, 0o700) }

func Lock(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrLocked
	}
	return err
}

func Unlock(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
