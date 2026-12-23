package folders

import "golang.org/x/sys/unix"

func publishRepository(rootFD int, stagingName, name string) error {
	return unix.RenameatxNp(rootFD, stagingName, rootFD, name, unix.RENAME_EXCL)
}
