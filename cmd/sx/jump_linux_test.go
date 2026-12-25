package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func TestForegroundJumpCleanup(t *testing.T) {
	fd, err := unix.PidfdOpen(os.Getpid(), 0)
	if err != nil {
		t.Skip("pidfds unavailable")
	}
	unix.Close(fd)
	if _, err := os.Stat("/proc/thread-self/children"); err != nil {
		t.Skip("process children unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestJumpCleanup$")
	tty, err := pty.Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	out, _ := io.ReadAll(tty)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("foreground job: %v\n%s", err, out)
	}
}
