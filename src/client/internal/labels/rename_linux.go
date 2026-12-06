package labels

import (
	"errors"

	"golang.org/x/sys/unix"
)

// renameNoReplace moves from in the folder fromDir to to in the folder toDir, and fails with EEXIST
// when to exists, so that an archive entry is never overwritten. A file system that refuses the flag
// gets a hard link, which fails the same way, and the removal of the source.
func renameNoReplace(fromDir int, from string, toDir int, to string) error {
	err := unix.Renameat2(fromDir, from, toDir, to, unix.RENAME_NOREPLACE)
	if !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.ENOSYS) {
		return err
	}
	if err := unix.Linkat(fromDir, from, toDir, to, 0); err != nil {
		return err
	}
	return unix.Unlinkat(fromDir, from, 0)
}
