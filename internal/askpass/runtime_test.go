package askpass

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func shortRuntimeDir(t *testing.T) string {
	t.Helper()
	base, err := filepath.Abs(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Both MkdirTemp suffixes can use up to ten decimal digits.
	const suffix = "1234567890"
	tooLong := len(filepath.Join(base, "sx-"+suffix, "sx", "askpass-"+suffix, "s")) > 103
	if tooLong {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, "sx-")
	if tooLong && (os.IsPermission(err) || errors.Is(err, syscall.EROFS)) {
		t.Skip("no writable short runtime directory")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	return dir
}
