package main

import (
	"context"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func TestPromptCancelWithPendingOutput(t *testing.T) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	// Leave the echo unread so a draining ioctl can block on systems
	// that keep output queued until the master reads it.
	if _, err := master.WriteString("x"); err != nil {
		t.Fatal(err)
	}
	waitInput := func(fd uintptr) {
		t.Helper()
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		if n, err := unix.Poll(fds, 2000); err != nil || n != 1 {
			t.Fatalf("waiting for terminal input: %d, %v", n, err)
		}
	}
	waitInput(master.Fd())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	done := make(chan error, 1)
	go func() {
		_, err := promptMaster(ctx, tty)
		done <- err
	}()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("prompt: %v", err)
		}
	case <-time.After(2 * time.Second):
		master.Close()
		<-done
		t.Fatal("prompt waited for terminal output to drain")
	}

	mode, err := unix.IoctlGetTermios(int(tty.Fd()), getTermios)
	if err != nil || mode.Lflag&unix.ECHO == 0 {
		t.Fatalf("echo not restored: %v", err)
	}
	if _, err := master.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	waitInput(tty.Fd())
	var line [2]byte
	if n, err := tty.Read(line[:]); err != nil || string(line[:n]) != "\n" {
		t.Fatalf("unfinished input left on the terminal: %q, %v", line[:n], err)
	}
}
