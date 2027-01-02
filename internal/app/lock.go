package app

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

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
	return lockedContext(context.Background(), fn)
}

func lockedContext(ctx context.Context, fn func() error) error {
	dir := paths.ConfigRoot()
	if err := fsutil.EnsureDir(dir); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := lockConfig(ctx, int(f.Fd())); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}

func lockConfig(ctx context.Context, fd int) error {
	if ctx.Done() == nil {
		return unix.Flock(fd, unix.LOCK_EX)
	}
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-poll.C:
		}
	}
}

// errNoChange from an editHosts fn skips the save.
var errNoChange = errors.New("no change")

// editHosts loads the hosts of tenant t, lets fn change them and saves them,
// all under the lock.
func editHosts(t string, fn func(f *config.HostsFile) error) error {
	return locked(func() error { return editHostsLocked(t, fn) })
}

func editHostsLocked(t string, fn func(f *config.HostsFile) error) error {
	f, err := config.LoadHosts(t)
	if err != nil {
		return err
	}
	return applyHostEdit(t, f, fn)
}

func applyHostEdit(t string, f *config.HostsFile, fn func(*config.HostsFile) error) error {
	if err := fn(f); err != nil {
		if err == errNoChange {
			return nil
		}
		return err
	}
	return saveHosts(t, f)
}

func sameHost(a, b config.Host) bool {
	if !slices.Equal(a.Groups, b.Groups) || !maps.Equal(a.Options, b.Options) {
		return false
	}
	// UpdateHost merges RequireBinding from the locked record.
	a.Groups, a.Options, a.RequireBinding = b.Groups, b.Options, b.RequireBinding
	return reflect.DeepEqual(a, b)
}
