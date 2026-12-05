package tui

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/resurrect"
)

func TestRunSIGHUP(t *testing.T) {
	if os.Getenv("SX_TEST_SIGHUP_CHILD") == "1" {
		o := Options{Tenant: "global"}
		if os.Getenv("SX_TEST_SIGNAL") == "TERM" {
			o.Restore = resurrect.NewStore(config.RestoreSettings())
		}
		if err := Run(o); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Run("SIGHUP", func(t *testing.T) { runSignal(t, syscall.SIGHUP) })
	// SIGTERM ends sx like SIGHUP and saves the layout
	t.Run("SIGTERM", func(t *testing.T) {
		runSignal(t, syscall.SIGTERM)
		if snaps, _ := filepath.Glob(filepath.Join(paths.ResurrectDir(), "snap-*.age")); len(snaps) != 1 {
			t.Fatalf("snapshots after SIGTERM: %v", snaps)
		}
	})
	// kill -INT; ctrl+c in raw mode is a key
	t.Run("SIGINT", func(t *testing.T) { runSignal(t, syscall.SIGINT) })
}

func runSignal(t *testing.T, sig syscall.Signal) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if err := config.CreateTenant("global"); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunSIGHUP$")
	cmd.Env = append(os.Environ(), "SX_TEST_SIGHUP_CHILD=1", "SX_TEST_SIGNAL="+map[syscall.Signal]string{syscall.SIGHUP: "HUP", syscall.SIGTERM: "TERM", syscall.SIGINT: "INT"}[sig])
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 30, Cols: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer ptmx.Close()
	defer cmd.Process.Kill()
	var output bytes.Buffer
	var mu sync.Mutex
	ready := make(chan struct{})
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		b := make([]byte, 4096)
		answered := false
		for {
			n, err := ptmx.Read(b)
			if n > 0 {
				if !answered && bytes.Contains(b[:n], []byte("\x1b[6n")) {
					_, _ = ptmx.Write([]byte("\x1b]11;rgb:0000/0000/0000\x1b\\\x1b[1;1R"))
					answered = true
				}
				mu.Lock()
				output.Write(b[:n])
				if bytes.Contains(output.Bytes(), []byte("no hosts yet")) {
					select {
					case <-ready:
					default:
						close(ready)
					}
				}
				mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		mu.Lock()
		got := output.String()
		mu.Unlock()
		t.Fatalf("TUI did not start: %q", got)
	}
	if err := cmd.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("%v exit: %v", sig, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("TUI did not exit after %v", sig)
	}
	<-readDone
	mu.Lock()
	defer mu.Unlock()
	for _, seq := range []string{"\x1b[?1006l", "\x1b[?1049l", "\x1b[?25h"} {
		if !bytes.Contains(output.Bytes(), []byte(seq)) {
			t.Errorf("missing terminal restore sequence %q", seq)
		}
	}
}
