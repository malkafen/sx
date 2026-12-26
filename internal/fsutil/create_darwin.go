package fsutil

import "golang.org/x/sys/unix"

func renameExclusive(tmp, dst string) error {
	return unix.RenamexNp(tmp, dst, unix.RENAME_EXCL)
}
