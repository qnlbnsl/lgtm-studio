package checkout

import (
	"os"

	"golang.org/x/sys/unix"
)

// exchange gives two files of a folder each other's name in one step.
func exchange(folder *os.File, a, b string) error {
	return unix.Renameat2(int(folder.Fd()), a, int(folder.Fd()), b, unix.RENAME_EXCHANGE)
}
