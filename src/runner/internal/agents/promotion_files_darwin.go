package agents

import "golang.org/x/sys/unix"

func renamePromotion(dir int, from, to string, exchange bool) error {
	flags := uint32(unix.RENAME_EXCL)
	if exchange {
		flags = unix.RENAME_SWAP
	}
	return unix.RenameatxNp(dir, from, dir, to, flags)
}
