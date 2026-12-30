package server

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func checkSocketRemoved(t *testing.T, sock string) {
	t.Helper()
	if _, err := os.Stat(sock); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected socket to be removed, stat returned %v", err)
	}
}

func TestServeWithoutClient(t *testing.T) {
	defer func(d time.Duration) { firstWait = d }(firstWait)
	firstWait = 50 * time.Millisecond
	for _, tc := range []struct {
		name   string
		script string
		code   int
	}{
		{"success", "exit 0", 0},
		{"signaled", "kill -TERM $$", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sock := filepath.Join(t.TempDir(), "s")
			code, err := Serve(sock, exec.Command("/bin/sh", "-c", tc.script))
			if err != nil || code != tc.code {
				t.Fatalf("code %d, error %v", code, err)
			}
			checkSocketRemoved(t, sock)
		})
	}
}

func TestServeStartFailure(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "s")
	code, err := Serve(sock, exec.Command(filepath.Join(dir, "missing")))
	if code != 1 || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("code %d, error %v", code, err)
	}
	checkSocketRemoved(t, sock)
}

func TestServeWaitFailure(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s")
	cmd := exec.Command("/bin/sh", "-c", "printf result")
	cmd.Stdout = &failedTerminal{}
	code, err := Serve(sock, cmd)
	if code != 1 || err != io.ErrClosedPipe {
		t.Fatalf("code %d, error %v", code, err)
	}
	checkSocketRemoved(t, sock)
}
