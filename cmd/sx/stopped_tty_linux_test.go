package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/runner"
)

func TestStoppedTerminalDiagnostic(t *testing.T) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer ptmx.Close()
	defer tty.Close()
	if err := unix.IoctlSetInt(int(tty.Fd()), unix.TCXONC, unix.TCOOFF); err != nil {
		t.Fatal(err)
	}
	defer unix.IoctlSetInt(int(tty.Fd()), unix.TCXONC, unix.TCOON)

	ctx, streams, stop := runContext(io.Discard, tty)
	defer stop()
	h := hostContext(ctx, time.Millisecond, streams.stdout, streams.stderr)
	defer h.stop()
	_, errOut := h.streams(0)
	if errOut != tty {
		t.Fatal("ssh did not inherit terminal")
	}
	<-h.ctx.Done()
	done := make(chan int, 1)
	go func() {
		done <- h.commandExit(ctx, "web1", runner.ExitTimeout, runner.ErrTimeout, errOut)
	}()
	select {
	case code := <-done:
		if code != runner.ExitTimeout {
			t.Fatalf("exit %d", code)
		}
	case <-time.After(5 * time.Second):
		unix.IoctlSetInt(int(tty.Fd()), unix.TCXONC, unix.TCOON)
		<-done
		t.Fatal("timeout diagnostic blocked on stopped terminal")
	}
}

func TestStoppedTerminalScriptDiagnostic(t *testing.T) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	if err := unix.IoctlSetInt(int(tty.Fd()), unix.TCXONC, unix.TCOOFF); err != nil {
		t.Fatal(err)
	}
	defer unix.IoctlSetInt(int(tty.Fd()), unix.TCXONC, unix.TCOON)
	ctx, streams, stop := runContext(tty, tty)
	defer stop()
	if streams.stdout.(*pipeWriter).gate != streams.stderr.(*pipeWriter).gate {
		t.Error("separate gates for the same tty")
	}
	h := hostContext(ctx, time.Millisecond, streams.stdout, streams.stderr)
	defer h.stop()
	_, errOut := h.streams(0)
	<-h.ctx.Done()
	done := make(chan struct{})
	go func() {
		defer close(done)
		w := hostWriters{}
		w.reportErrors(h, &runResult{Error: "timeout", Exit: 124}, runner.ErrTimeout, errOut)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		unix.IoctlSetInt(int(tty.Fd()), unix.TCXONC, unix.TCOON)
		<-done
		t.Fatal("script diagnostic blocked")
	}
}

func TestTerminalBlockedDuringWrite(t *testing.T) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	ctx, streams, stop := runContext(tty, io.Discard)
	defer stop()
	h := hostContext(ctx, time.Millisecond, streams.stdout, streams.stderr)
	defer h.stop()
	done := make(chan error, 1)
	go func() {
		_, err := h.stdout.Write(make([]byte, 1<<20))
		done <- err
	}()
	select {
	case err := <-done:
		if err != runner.ErrOutputInterrupted {
			t.Fatalf("terminal write: %v", err)
		}
	case <-time.After(5 * time.Second):
		master.Close()
		<-done
		t.Fatal("terminal write did not stop")
	}
	master.Close()
	select {
	case h.stdout.(*pipeWriter).gate <- struct{}{}:
	case <-time.After(3 * time.Second):
		t.Fatal("terminal write did not release gate")
	}
}

func TestTerminalAliasGate(t *testing.T) {
	if os.Getenv("SX_TEST_TTY_ALIAS") == "1" {
		alias, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer alias.Close()
		_, streams, stop := runContext(os.Stdin, alias)
		defer stop()
		if streams.stdout.(*pipeWriter).gate != streams.stderr.(*pipeWriter).gate {
			t.Fatal("separate gates for the same tty via /dev/tty")
		}
		return
	}
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTerminalAliasGate$")
	cmd.Stdin = tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	cmd.Env = append(os.Environ(), "SX_TEST_TTY_ALIAS=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
