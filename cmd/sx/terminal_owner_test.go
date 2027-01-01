package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/server"
	"github.com/malkafen/sx/internal/ttyio"
	"github.com/malkafen/sx/internal/tui"
)

func TestTerminalHandoff(t *testing.T) {
	switch os.Getenv("SX_TEST_HANDOFF") {
	case "prepare":
		prepareAfterHandoff(t)
		os.Exit(0)
	case "supervisor":
		superviseHandoff(t)
		return
	case "attached", "signal":
		os.Exit(attach(nil, tui.Options{}, false, os.Stderr))
	case "direct":
		if err := tui.Run(tui.Options{Tenant: "global"}); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	for _, kind := range []string{"direct", "attached", "prepare", "signal"} {
		for _, stop := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/tostop=%v", kind, stop), func(t *testing.T) {
				handoffPTY(t, kind, stop)
			})
		}
	}
}

func handoffPTY(t *testing.T, kind string, tostop bool) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer slave.Close()
	if err := pty.Setsize(slave, &pty.Winsize{Rows: 30, Cols: 100}); err != nil {
		t.Fatal(err)
	}
	fd := int(slave.Fd())
	mode, err := unix.IoctlGetTermios(fd, getTermios)
	if err != nil {
		t.Fatal(err)
	}
	mode.Lflag &^= unix.TOSTOP
	if tostop {
		mode.Lflag |= unix.TOSTOP
	}
	if err := unix.IoctlSetTermios(fd, setTermios, mode); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTerminalHandoff$")
	cmd.Env = append(os.Environ(), "SX_TEST_HANDOFF=supervisor", "SX_TEST_KIND="+kind)
	cmd.Stdin = slave
	cmd.ExtraFiles = []*os.File{master}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
}

func superviseHandoff(t *testing.T) {
	master := os.NewFile(3, "master")
	defer master.Close()
	kind := os.Getenv("SX_TEST_KIND")
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	if err := config.CreateTenant("global"); err != nil {
		t.Fatal(err)
	}
	marker := "no hosts yet"
	var detach func()
	if kind == "attached" || kind == "signal" {
		marker = "\x1b[?2004h"
		detach = handoffServer(t)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTerminalHandoff$")
	child.Env = append(os.Environ(), "SX_TEST_HANDOFF="+kind, "TERM=xterm-kitty")
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdin, os.Stdin
	child.SysProcAttr = &syscall.SysProcAttr{Foreground: true}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	}()
	waitForHandoff(t, master, marker)
	initial := reclaimTerminal(t)
	if _, err := master.WriteString("x"); err != nil {
		t.Fatal(err)
	}
	if kind == "attached" {
		detach()
	} else if kind != "prepare" {
		if err := child.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
	}
	waitHandoffChild(t, child, kind)
	checkHandoff(t, master, initial)
}

func handoffServer(t *testing.T) func() {
	dir, err := os.MkdirTemp("", "sx-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	socket, err := server.SocketPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(socket), 0700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return func() {
		if err := ln.SetDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		conn, err := ln.AcceptUnix()
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		var hello [9]byte
		if _, err := io.ReadFull(conn, hello[:]); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Write([]byte("D\x00\x00\x00\x04done")); err != nil {
			t.Fatal(err)
		}
	}
}

func waitForHandoff(t *testing.T, master *os.File, marker string) {
	var buf strings.Builder
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		part := handoffRead(t, master, 50)
		if part == "" && strings.Contains(buf.String(), marker) {
			return
		}
		buf.WriteString(part)
	}
	t.Fatalf("no %q in %q", marker, buf.String())
}

func handoffRead(t *testing.T, f *os.File, ms int) string {
	t.Helper()
	fds := []unix.PollFd{{Fd: int32(f.Fd()), Events: unix.POLLIN}}
	for {
		n, err := unix.Poll(fds, ms)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return ""
		}
		var buf [4096]byte
		n, err = f.Read(buf[:])
		if err != nil {
			t.Fatal(err)
		}
		return string(buf[:n])
	}
}

func reclaimTerminal(t *testing.T) *unix.Termios {
	// SysProcAttr.Foreground performs TIOCSPGRP before restoring the
	// child's signal mask, just as a shell reclaiming the terminal does.
	cmd := exec.Command("true")
	cmd.SysProcAttr = &syscall.SysProcAttr{Foreground: true, Pgid: unix.Getpgrp()}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	mode, err := unix.IoctlGetTermios(0, getTermios)
	if err != nil || mode.Lflag&(unix.ECHO|unix.ICANON) != 0 {
		t.Fatalf("not raw: %+v, %v", mode, err)
	}
	mode.Lflag ^= unix.ECHOK
	if err := unix.IoctlSetTermios(0, setTermios, mode); err != nil {
		t.Fatal(err)
	}
	saved, err := unix.IoctlGetTermios(0, getTermios)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func checkHandoff(t *testing.T, master *os.File, saved *unix.Termios) {
	now, err := unix.IoctlGetTermios(0, getTermios)
	if err != nil || *now != *saved {
		t.Errorf("new owner's terminal changed: %+v, %v", now, err)
	}
	if got := handoffRead(t, master, 0); got != "" {
		t.Errorf("background output %q", got)
	}
	if got := handoffRead(t, os.Stdin, 100); got != "x" {
		t.Errorf("new owner's input %q", got)
	}
}

func prepareAfterHandoff(t *testing.T) {
	if _, err := term.MakeRaw(0); err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(os.Stdout, "no hosts yet")
	for !ttyio.Background(0) {
		time.Sleep(time.Millisecond)
	}
	if err := ttyio.PollReads(0); err != io.EOF {
		t.Fatalf("prepared background input: %v", err)
	}
}

func waitHandoffChild(t *testing.T, child *exec.Cmd, kind string) {
	t.Helper()
	err := child.Wait()
	if kind == "signal" {
		if child.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGTERM {
			t.Fatalf("background termination: %v", child.ProcessState)
		}
	} else if err != nil {
		t.Fatalf("background exit: %v", err)
	}
}
