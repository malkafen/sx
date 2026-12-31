package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func TestStartupTerminal(t *testing.T) {
	if os.Getenv("SX_TEST_STARTUP") == "1" {
		if os.Getenv("TERM") != "xterm-256color" || os.Getenv("TMUX") != "fixture" {
			os.Exit(1)
		}
		os.Exit(run([]string{"-v"}, os.Stdout, os.Stderr))
	}
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer ptmx.Close()
	defer tty.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStartupTerminal$")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	checkTmuxStartup(t, cmd)
	state, err := unix.IoctlGetTermios(int(tty.Fd()), getTermios)
	if err != nil {
		t.Fatal(err)
	}
	if state.Lflag&(unix.ECHO|unix.ICANON) != unix.ECHO|unix.ICANON {
		t.Errorf("terminal flags %#x", state.Lflag)
	}
	tty.Close()
	buf := make([]byte, 256)
	n, err := ptmx.Read(buf)
	if err != nil || !bytes.HasPrefix(buf[:n], []byte("sx ")) {
		t.Fatalf("output %q, error %v", buf[:n], err)
	}
}

func checkTmuxStartup(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(bin+"/tmux", []byte("#!/bin/sh\necho unexpected-tmux >&2\n: > \"$PATH/invoked\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(os.Environ(), "CI=", "TERM=xterm-256color", "SX_TEST_STARTUP=1",
		"NO_COLOR=", "CLICOLOR=", "COLORTERM=", "PATH="+bin, "TMUX=fixture")
	if err := cmd.Run(); err != nil {
		t.Errorf("startup: %v", err)
	}
	if _, err := os.Stat(bin + "/invoked"); !os.IsNotExist(err) {
		t.Error("startup ran tmux")
	}
}
