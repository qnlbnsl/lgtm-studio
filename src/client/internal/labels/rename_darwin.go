package labels

import "golang.org/x/sys/unix"

// renameNoReplace moves from in the folder fromDir to to in the folder toDir, and fails with EEXIST
// when to exists, so that an archive entry is never overwritten.
func renameNoReplace(fromDir int, from string, toDir int, to string) error {
	return unix.RenameatxNp(fromDir, from, toDir, to, unix.RENAME_EXCL)
}
