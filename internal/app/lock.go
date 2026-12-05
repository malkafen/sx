package app

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// locked runs fn holding an exclusive lock on sx's configuration, so that
// read-modify-write changes of hosts.yaml and the vault made at the same
// time by several sx processes (a TUI, sx run, sx cp) do not overwrite each
// other. It is not reentrant: fn must not call locked again.
func locked(fn func() error) error {
	dir := paths.ConfigRoot()
	if err := fsutil.EnsureDir(dir); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	return fn()
}

// errNoChange from an editHosts fn skips the save.
var errNoChange = errors.New("no change")

// editHosts loads the hosts of tenant t, lets fn change them and saves them,
// all under the lock.
func editHosts(t string, fn func(f *config.HostsFile) error) error {
	return locked(func() error {
		f, err := config.LoadHosts(t)
		if err != nil {
			return err
		}
		if err := fn(f); err != nil {
			if err == errNoChange {
				return nil
			}
			return err
		}
		return saveHosts(t, f)
	})
}
