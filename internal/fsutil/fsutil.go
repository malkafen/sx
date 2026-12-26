// Package fsutil provides atomic, permission-safe file writes.
package fsutil

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// EnsureDir creates dir (and parents) with 0700 and tightens an existing leaf dir.
func EnsureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// WriteAtomic writes data to path via temp file + fsync + rename.
func WriteAtomic(path string, data []byte, perm os.FileMode) error {
	if err := EnsureDir(filepath.Dir(path)); err != nil {
		return err
	}
	return Replace(path, data, perm)
}

// Replace is WriteAtomic for a file in a directory that is not sx's own:
// the directory must exist and keeps its mode.
func Replace(path string, data []byte, perm os.FileMode) error {
	return writeAtomic(path, data, perm, os.Rename)
}

// Create writes a new file atomically in an existing directory, failing if path exists.
func Create(path string, data []byte, perm os.FileMode) error {
	return writeAtomic(path, data, perm, publishNew)
}

func publishNew(tmp, dst string) error {
	switch err := renameExclusive(tmp, dst); err {
	case nil:
		return nil
	case unix.ENOSYS, unix.EINVAL, unix.ENOTSUP, unix.EPERM:
		// Older kernels and some filesystems lack exclusive rename.
		if err := os.Link(tmp, dst); err != nil {
			return err
		}
		return os.Remove(tmp)
	default:
		return &os.LinkError{Op: "rename", Old: tmp, New: dst, Err: err}
	}
}

func writeAtomic(path string, data []byte, perm os.FileMode, publish func(string, string) error) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := publish(tmp, path); err != nil {
		return err
	}
	ok = true
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

// AppendJSONL appends one JSON record to a 0600 file.
func AppendJSONL(path string, v any) error {
	if err := EnsureDir(filepath.Dir(path)); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_ = f.Chmod(0o600)
	_, err = f.Write(append(b, '\n'))
	return err
}

// ReadJSONL calls fn for each line of path; returns nil if file is missing.
func ReadJSONL(path string, fn func([]byte)) error {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		fn(sc.Bytes())
	}
	return sc.Err()
}

// CheckPerm reports a problem if path is accessible by group/others.
func CheckPerm(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s has mode %o, expected no group/other access", path, st.Mode().Perm())
	}
	return nil
}
