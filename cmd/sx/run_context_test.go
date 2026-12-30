package main

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func TestRunContextMergedPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	fd, err := unix.FcntlInt(w.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	alias := os.NewFile(uintptr(fd), "alias")
	defer alias.Close()

	ctx, streams, stop := runContext(w, alias)
	checkOutputBinding(t, streams.stdout.(*pipeWriter), w)
	if ctx.Err() != nil {
		t.Error("run context canceled before stop")
	}
	stop()
	if ctx.Err() != context.Canceled {
		t.Fatal("run context still active")
	}
	if streams.stdout != streams.stderr {
		t.Fatal("separate writers for duplicated pipe")
	}
	checkRunFiles(t, streams.stdout.(*pipeWriter), w)
	if _, err := alias.Stat(); err != nil {
		t.Fatalf("duplicate closed: %v", err)
	}
}

func TestRunContextSeparateOutputs(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	r2, w2, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	defer w2.Close()

	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	checkSeparateOutputs(t, w, w2)
	checkSeparateOutputs(t, tty, w)
	checkSeparateOutputs(t, w, tty)
}

func checkSeparateOutputs(t *testing.T, stdout, stderr *os.File) {
	t.Helper()
	_, streams, stop := runContext(stdout, stderr)
	a, b := streams.stdout.(*pipeWriter), streams.stderr.(*pipeWriter)
	checkOutputBinding(t, a, stdout)
	checkOutputBinding(t, b, stderr)
	stop()
	if a.gate == nil || b.gate == nil || a.gate == b.gate {
		t.Fatal("independent outputs need separate gates")
	}
	checkRunFiles(t, a, stdout)
	checkRunFiles(t, b, stderr)
}

func checkOutputBinding(t *testing.T, writer *pipeWriter, caller *os.File) {
	t.Helper()
	want, err := caller.Stat()
	if err != nil {
		t.Error(err)
		return
	}
	if got, err := writer.file.Stat(); err != nil || !os.SameFile(got, want) {
		t.Errorf("output bound to the wrong destination: %v", err)
	}
}

func checkRunFiles(t *testing.T, writer *pipeWriter, caller *os.File) {
	t.Helper()
	if _, err := caller.Stat(); err != nil {
		t.Fatalf("caller file closed: %v", err)
	}
	if writer.file != caller {
		if _, err := writer.file.Stat(); !errors.Is(err, os.ErrClosed) {
			t.Fatalf("private pipe after stop: %v", err)
		}
	}
}

func TestRunContextTerminal(t *testing.T) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()

	checkTerminalBinding(t, tty, tty)
	second, other, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	defer other.Close()
	checkTerminalBinding(t, tty, other)
}

func checkTerminalBinding(t *testing.T, stdout, stderr *os.File) {
	t.Helper()
	_, streams, stop := runContext(stdout, stderr)
	stop()
	a, b := streams.stdout.(*pipeWriter), streams.stderr.(*pipeWriter)
	if a == b || a.file != stdout || b.file != stderr {
		t.Fatal("terminal writers must keep their original destinations")
	}
	if !a.tty || !b.tty || a.gate == nil || a.gate != b.gate {
		t.Fatal("terminal writers need a shared gate")
	}
	checkDrainStart(t, a, b)
	checkRunFiles(t, a, stdout)
	checkRunFiles(t, b, stderr)
}

func checkDrainStart(t *testing.T, a, b *pipeWriter) {
	t.Helper()
	before := time.Now()
	start := a.drainStart()
	if start.Before(before) || b.drainStart() != start || a.drainStart() != start {
		t.Fatal("terminal drain must start on first use and share one deadline")
	}
}
