package fsutil

import (
	"fmt"
	"os"
	"path/filepath"
)

// EnsureConfigDir keeps the permissions of an external directory linked into a profile.
func EnsureConfigDir(dir string) error {
	if st, err := os.Lstat(dir); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return os.MkdirAll(dir, 0o700)
	}
	return EnsureDir(dir)
}

// WriteLinked is WriteAtomic for a configuration file that may be a symlink
// to an existing regular file. Only the configuration directory is private.
func WriteLinked(path string, data []byte, perm os.FileMode) error {
	if err := EnsureConfigDir(filepath.Dir(path)); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) || err == nil && info.Mode()&os.ModeSymlink == 0 {
		return Replace(path, data, perm)
	}
	if err != nil {
		return err
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	before, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() {
		return fmt.Errorf("%s: link target is not a regular file", path)
	}
	return writeAtomic(target, data, perm, func(tmp, dst string) error {
		return publishLinked(path, before, tmp, dst)
	})
}

func publishLinked(path string, before os.FileInfo, tmp, dst string) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	now, err := os.Lstat(dst)
	if err != nil {
		return err
	}
	if target != dst || !os.SameFile(before, now) || before.Size() != now.Size() || !before.ModTime().Equal(now.ModTime()) {
		return fmt.Errorf("%s changed while saving", path)
	}
	return os.Rename(tmp, dst)
}
