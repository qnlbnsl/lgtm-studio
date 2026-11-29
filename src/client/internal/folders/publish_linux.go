package folders

import "golang.org/x/sys/unix"

func publishRepository(rootFD int, stagingName, name string) error {
	return unix.Renameat2(rootFD, stagingName, rootFD, name, unix.RENAME_NOREPLACE)
}
