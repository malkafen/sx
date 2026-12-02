package tui

import (
	"bytes"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/malkafen/sx/internal/config"
)

func TestRunSIGHUP(t *testing.T) {
	if os.Getenv("SX_TEST_SIGHUP_CHILD") == "1" {
		if err := Run(Options{Tenant: "global"}); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if err := config.CreateTenant("global"); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunSIGHUP$")
	cmd.Env = append(os.Environ(), "SX_TEST_SIGHUP_CHILD=1")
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
	if err := cmd.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("SIGHUP exit: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("TUI did not exit after SIGHUP")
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
