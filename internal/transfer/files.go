package transfer

import (
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"syscall"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/sys/unix"
)

type file interface {
	io.ReadWriteCloser
	Stat() (os.FileInfo, error)
	Chmod(os.FileMode) error
	Sync() error
}

type filesystem struct {
	remote *sftp.Client
}

func (fs filesystem) open(name string, flags int) (file, error) {
	if fs.remote != nil {
		return fs.remote.OpenFile(name, flags)
	}
	return os.OpenFile(name, flags, 0o600)
}

func (fs filesystem) lstat(name string) (os.FileInfo, error) {
	if fs.remote != nil {
		return fs.remote.Lstat(name)
	}
	return os.Lstat(name)
}

func (fs filesystem) regular(name string) (os.FileInfo, error) {
	info, err := fs.lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	return info, nil
}

func (fs filesystem) destination(target, source string) (string, os.FileInfo, error) {
	info, err := fs.lstat(target)
	if err == nil && info.IsDir() {
		// Cleaning a/../b would change the destination when a is a symlink.
		target = strings.TrimSuffix(target, "/") + "/" + path.Base(source)
		info, err = fs.lstat(target)
	}
	if errors.Is(err, os.ErrNotExist) && !strings.HasSuffix(target, "/") {
		return target, nil, nil
	}
	if err != nil {
		return target, nil, err
	}
	if !info.Mode().IsRegular() {
		return target, nil, errors.New("destination is not a regular file")
	}
	return target, info, nil
}

func (fs filesystem) link(old, new string) error {
	if fs.remote != nil {
		return fs.remote.Link(old, new)
	}
	return os.Link(old, new)
}

func (fs filesystem) replace(old, new string) error {
	if fs.remote != nil {
		return fs.remote.PosixRename(old, new)
	}
	return os.Rename(old, new)
}

func (fs filesystem) remove(name string) error {
	if fs.remote != nil {
		return fs.remote.Remove(name)
	}
	return os.Remove(name)
}

func (fs filesystem) supports(extension string) bool {
	if fs.remote == nil {
		return true
	}
	_, ok := fs.remote.HasExtension(extension + "@openssh.com")
	return ok
}

func (fs filesystem) sync(out file) error {
	if !fs.supports("fsync") {
		return nil
	}
	return out.Sync()
}

func (fs filesystem) chmod(name string, mode os.FileMode) error {
	if fs.remote != nil {
		return fs.remote.Chmod(name, mode)
	}
	return os.Chmod(name, mode)
}

func accessTime(in file) (time.Time, error) {
	if local, ok := in.(*os.File); ok {
		var st unix.Stat_t
		err := unix.Fstat(int(local.Fd()), &st)
		return time.Unix(st.Atim.Unix()), err
	}
	info, err := in.Stat()
	if err != nil {
		return time.Time{}, err
	}
	return info.Sys().(*sftp.FileStat).AccessTime(), nil
}

func (fs filesystem) times(name string, atime, mtime time.Time) error {
	if fs.remote != nil {
		return fs.remote.Chtimes(name, atime, mtime)
	}
	return os.Chtimes(name, atime, mtime)
}

func (fs filesystem) owner(name string, old os.FileInfo) error {
	info, err := fs.regular(name)
	if err != nil {
		return err
	}
	if fs.remote != nil {
		from, to := info.Sys().(*sftp.FileStat), old.Sys().(*sftp.FileStat)
		if from.UID != to.UID || from.GID != to.GID {
			return fs.remote.Chown(name, int(to.UID), int(to.GID))
		}
		return nil
	}
	from, to := info.Sys().(*syscall.Stat_t), old.Sys().(*syscall.Stat_t)
	if from.Uid != to.Uid || from.Gid != to.Gid {
		return os.Chown(name, int(to.Uid), int(to.Gid))
	}
	return nil
}
