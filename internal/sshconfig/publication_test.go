package sshconfig

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/paths"
)

func TestSyncWaitsBeforeLoading(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"list", func() error { _, err := SyncTenant(t.Context(), "lab"); return err }},
		{"regenerate", Regenerate},
		{"sync", Sync},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testHome(t)
			saveTenants(t)
			dir, err := os.Open(paths.ConfigRoot())
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- tc.run() }()
			select {
			case err := <-done:
				t.Fatalf("published under another writer's lock: %v", err)
			case <-time.After(75 * time.Millisecond):
			}
			writeFile(t, paths.HostsFile("lab"), "hosts: []\n")
			if err := unix.Flock(int(dir.Fd()), unix.LOCK_UN); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			checkFile(t, paths.GeneratedSSHConfig(), goldenHeader+"\n# --- tenant lab ---\n"+opsConfig)
		})
	}
}

func TestSyncReadOnlyDirectory(t *testing.T) {
	testHome(t)
	saveTenants(t)
	if err := Sync(); err != nil {
		t.Fatal(err)
	}
	path := paths.ConfigRoot()
	if err := os.Chmod(path, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(path, 0700); err != nil {
			t.Error(err)
		}
	})
	if err := Sync(); err != nil {
		t.Fatal(err)
	}
	checkMode(t, path, os.ModeDir|0500)
}

func TestSyncCancellationAndLoadError(t *testing.T) {
	testHome(t)
	saveTenants(t)
	loadErr := breakTenant(t)
	dir, err := os.Open(paths.ConfigRoot())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := SyncContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("sync: %v", err)
	}
	if f, err := SyncTenant(ctx, "ops"); f != nil || err == nil || err.Error() != loadErr {
		t.Fatalf("got %v, %v; want %s", f, err, loadErr)
	}
}

func TestConcurrentAliasReaders(t *testing.T) {
	testHome(t)
	saveTenants(t)
	if err := Sync(); err != nil {
		t.Fatal(err)
	}
	dir, err := os.Open(paths.ConfigRoot())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := SyncContext(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncTenant(ctx, "lab"); err != nil {
		t.Fatal(err)
	}
}

type aliasWait struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (w *aliasWait) Done() <-chan struct{} {
	w.once.Do(func() { close(w.waiting) })
	return w.Context.Done()
}

func TestSyncReloadsAfterSharedCheck(t *testing.T) {
	testHome(t)
	saveTenants(t)
	dir, err := os.Open(paths.ConfigRoot())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	// Only the exclusive acquisition has to wait and select on Done.
	ctx := &aliasWait{Context: t.Context(), waiting: make(chan struct{})}
	done := make(chan error, 1)
	go func() { _, err := SyncTenant(ctx, "lab"); done <- err }()
	select {
	case <-ctx.waiting:
	case err := <-done:
		t.Fatalf("published while shared lock held: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("no wait for publication lock")
	}
	writeFile(t, paths.HostsFile("lab"), "hosts: []\n")
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	checkFile(t, paths.GeneratedSSHConfig(), goldenHeader+"\n# --- tenant lab ---\n"+opsConfig)
}
