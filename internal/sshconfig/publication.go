package sshconfig

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// Hold a separate lock from before loading the first tenant until publication.
// Inventory edits can already hold the configuration lock when regenerating.
func publicationLock(ctx context.Context, mode int) (*os.File, error) {
	dir := paths.ConfigRoot()
	f, err := os.Open(dir)
	if os.IsNotExist(err) {
		if err := fsutil.EnsureDir(dir); err != nil {
			return nil, err
		}
		f, err = os.Open(dir)
	}
	if err != nil {
		return nil, err
	}
	return lockDirectory(ctx, f, mode, "ssh_config")
}

func lockDirectory(ctx context.Context, f *os.File, mode int, name string) (*os.File, error) {
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		err := unix.Flock(int(f.Fd()), mode|unix.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-deadline.C:
			f.Close()
			return nil, errors.New(name + " busy, retry shortly")
		case <-poll.C:
		}
	}
}

var errNeedsWrite = errors.New("aliases need updating")

// Never upgrade a shared lock in place. Another writer can publish in
// between, so load all inventories again under the exclusive lock.
func refresh(ctx context.Context, load func(bool) error) error {
	err := withPublicationLock(ctx, unix.LOCK_SH, load)
	if err != errNeedsWrite {
		return err
	}
	return withPublicationLock(ctx, unix.LOCK_EX, load)
}

func withPublicationLock(ctx context.Context, mode int, load func(bool) error) error {
	lock, err := publicationLock(ctx, mode)
	if err != nil {
		return err
	}
	defer lock.Close()
	return load(mode == unix.LOCK_EX)
}
