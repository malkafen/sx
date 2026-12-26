package fsutil

import "golang.org/x/sys/unix"

func renameExclusive(tmp, dst string) error {
	return unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
}
