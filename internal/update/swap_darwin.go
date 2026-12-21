package update

import "golang.org/x/sys/unix"

func swapBundle(current, next string) error {
	return unix.RenamexNp(current, next, unix.RENAME_SWAP)
}
