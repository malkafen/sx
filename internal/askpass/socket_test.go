package askpass

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestStartLongRuntimePath(t *testing.T) {
	base := socketTestDir(t)
	t.Setenv("HOME", filepath.Join(t.TempDir(), strings.Repeat("h", 120)))
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("XDG_CACHE_HOME", "")

	t.Run("short temp", func(t *testing.T) {
		t.Setenv("TMPDIR", base)
		checkFallbackSocket(t, base)
	})
	t.Run("near limit", func(t *testing.T) {
		limit := len(syscall.RawSockaddrUnix{}.Path) - 1
		padding := limit - len(filepath.Join(base, "x", "askpass-1234567890", "s"))
		tmp := filepath.Join(base, "x"+strings.Repeat("t", padding))
		if err := os.Mkdir(tmp, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TMPDIR", tmp)
		checkFallbackSocket(t, tmp)
	})
	t.Run("runtime name too long", func(t *testing.T) {
		t.Setenv("XDG_RUNTIME_DIR", filepath.Join(t.TempDir(), strings.Repeat("r", 4096)))
		t.Setenv("TMPDIR", base)
		checkFallbackSocket(t, base)
	})
	t.Run("temp name too long", func(t *testing.T) {
		t.Setenv("TMPDIR", filepath.Join(t.TempDir(), strings.Repeat("t", 4096)))
		checkLastFallback(t)
	})
	t.Run("long temp", func(t *testing.T) {
		tmp := filepath.Join(t.TempDir(), strings.Repeat("t", 120))
		if err := os.Mkdir(tmp, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TMPDIR", tmp)
		checkLastFallback(t)
		for _, dir := range []string{paths.RuntimeDir(), tmp} {
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Errorf("expected empty directory %q, got %v, %v", dir, entries, err)
			}
		}
	})
}

func socketTestDir(t *testing.T) string {
	t.Helper()
	tmpRoot, err := filepath.Abs(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmpRoot)
	base := t.TempDir()
	// Keep the test paths short even when the only writable directory has a long name.
	if len(filepath.Join(base, "x", "askpass-1234567890", "s")) >= len(syscall.RawSockaddrUnix{}.Path) {
		t.Chdir(base)
		base = "."
	}
	return base
}

func checkLastFallback(t *testing.T) {
	t.Helper()
	probe, err := os.MkdirTemp("/tmp", "sx-")
	if err == nil {
		if err := os.Remove(probe); err != nil {
			t.Fatal(err)
		}
		checkFallbackSocket(t, "/tmp")
		return
	}
	if !errors.Is(err, syscall.EROFS) && !os.IsPermission(err) {
		t.Fatal(err)
	}
	s, startErr := Start(nil, nil)
	if s != nil {
		s.Close()
		t.Fatal("askpass started without a writable short path")
	}
	if !errors.Is(startErr, errors.Unwrap(err)) {
		t.Fatalf("Start error %v, want the temporary directory error %v", startErr, err)
	}
}
