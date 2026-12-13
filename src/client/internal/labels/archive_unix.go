//go:build !windows

package labels

import "golang.org/x/sys/unix"

const otherVolume = unix.EXDEV

func validComponent(string) bool { return true }

func unlinkAt(parent int, name string) error { return unix.Unlinkat(parent, name, 0) }

func restoreAt(fromDir int, from string, toDir int, to string) error {
	return unix.Renameat(fromDir, from, toDir, to)
}
