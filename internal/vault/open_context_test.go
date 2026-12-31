package vault

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/paths"
)

func vaultTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func freshOpenContext(t *testing.T) {
	t.Helper()
	factor := WorkFactor
	t.Cleanup(func() { WorkFactor = factor })
	t.Setenv("XDG_CONFIG_HOME", vaultTempDir(t))
	t.Setenv("XDG_RUNTIME_DIR", vaultTempDir(t))
	WorkFactor = 10
	Forget()
	t.Cleanup(Forget)
}

func TestOpenContextCache(t *testing.T) {
	freshOpenContext(t)
	const master = "test master phrase"
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if d, err := OpenContext(ctx, master); d != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled before stat: %v", err)
	}
	data := &Data{}
	data.Set("lab", "web", "sample")
	data.Bind("lab", "web", "192.0.2.1")
	if err := Save(master, data); err != nil {
		t.Fatal(err)
	}
	before := decrypts()
	if d, err := OpenContext(ctx, master); d != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled with cached data: %v", err)
	}
	for range 2 {
		d, err := OpenContext(t.Context(), master)
		if err != nil {
			t.Fatal(err)
		}
		if d.Bindings["lab/web"] != "192.0.2.1" {
			t.Fatal("caller changed the cached binding")
		}
		d.Bind("lab", "web", "192.0.2.2")
	}
	if decrypts() != before {
		t.Fatal("cache miss after canceled open")
	}
}

func TestOpenContextCanceledAfterDecrypt(t *testing.T) {
	freshOpenContext(t)
	const master = "test master phrase"
	if err := Save(master, &Data{}); err != nil {
		t.Fatal(err)
	}
	Forget()
	before := decrypts()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	afterDecrypt = cancel
	t.Cleanup(func() { afterDecrypt = nil })
	if d, err := OpenContext(ctx, master); d != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled after decrypt: %v", err)
	}
	afterDecrypt = nil
	if decrypts() != before {
		t.Fatal("canceled open counted as a successful decrypt")
	}
	if _, err := Open(master); err != nil {
		t.Fatal(err)
	}
	if decrypts() != before+1 {
		t.Fatal("canceled open populated the cache")
	}
}

func TestScryptLockRetry(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", vaultTempDir(t))
	if err := os.MkdirAll(paths.RuntimeDir(), 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(paths.RuntimeDir(), "scrypt.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var result int
		var deriveErr error
		done := make(chan struct{})
		go func() {
			defer close(done)
			result, deriveErr = withScrypt(ctx, func() (int, error) {
				if err := unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB); err != unix.EWOULDBLOCK {
					return 0, errors.New("expected exclusive lock during derivation")
				}
				return 42, nil
			})
		}()
		synctest.Wait()
		select {
		case <-done:
			t.Fatalf("finished while lock held: %v", deriveErr)
		default:
		}
		if err := unix.Flock(int(f.Fd()), unix.LOCK_UN); err != nil {
			t.Fatal(err)
		}
		<-done
		if result != 42 || deriveErr != nil {
			t.Fatalf("after unlock: %d, %v", result, deriveErr)
		}
	})
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatalf("lock still held: %v", err)
	}
}
