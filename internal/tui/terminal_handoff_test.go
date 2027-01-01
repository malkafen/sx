package tui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/creack/pty"
)

func TestFinalViewAfterHandoff(t *testing.T) {
	mode := os.Getenv("SX_TEST_VIEW_MODE")
	switch os.Getenv("SX_TEST_VIEW_ROLE") {
	case "job":
		if !runFinalView(mode) {
			os.Exit(11)
		}
		os.Exit(0)
	case "shell":
		takeBackView(t, mode)
		return
	}
	for _, name := range []string{"tostop", "-tostop", "redirect", "interrupt", "write error"} {
		t.Run(name, func(t *testing.T) { startViewShell(t, name) })
	}
}

func startViewShell(t *testing.T, mode string) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	if err := pty.Setsize(tty, &pty.Winsize{Rows: 30, Cols: 100}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFinalViewAfterHandoff$")
	cmd.Env = append(os.Environ(), "SX_TEST_VIEW_ROLE=shell", "SX_TEST_VIEW_MODE="+mode)
	cmd.Stdin = tty
	cmd.ExtraFiles = []*os.File{master}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
}

func takeBackView(t *testing.T, mode string) {
	setup(t, "global")
	t.Setenv("TMUX", "")
	master := os.NewFile(3, "master")
	defer master.Close()
	flag := "tostop"
	if mode == "-tostop" {
		flag = mode
	}
	stty := exec.Command("stty", flag)
	stty.Stdin = os.Stdin
	if err := stty.Run(); err != nil {
		t.Fatal(err)
	}
	var trace bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	job := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFinalViewAfterHandoff$")
	job.Dir = t.TempDir()
	job.Env = append(os.Environ(), "SX_TEST_VIEW_ROLE=job", "TERM=xterm-kitty", "TEA_DEBUG=1")
	job.Stdin, job.Stdout, job.Stderr = os.Stdin, os.Stdin, os.Stdin
	if mode == "redirect" {
		job.Stderr = &trace
	}
	job.SysProcAttr = &syscall.SysProcAttr{Foreground: true}
	if err := job.Start(); err != nil {
		t.Fatal(err)
	}
	defer job.Process.Kill()
	terminalUntil(t, master, "overlay ready")
	shell := exec.Command("true")
	shell.SysProcAttr = &syscall.SysProcAttr{Foreground: true, Pgid: syscall.Getpgrp()}
	if err := shell.Run(); err != nil {
		t.Fatal(err)
	}
	if err := job.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := job.Wait(); err != nil {
		t.Fatalf("background job: %v", err)
	}
	writeInput(t, os.Stdin, "shell prompt")
	if tail := terminalUntil(t, master, "shell prompt"); strings.Contains(tail, "Caught panic") {
		t.Fatal("panic reached the next job")
	}
	if mode == "redirect" {
		checkViewTrace(t, job.Dir, trace.String())
	}
}

func checkViewTrace(t *testing.T, dir, trace string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "bubbletea-panic-*.log"))
	if err != nil || len(files) != 1 {
		t.Fatalf("panic log: %v, %v", files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil || !strings.Contains(trace, "test renderer failure") || !bytes.Contains(data, []byte("test renderer failure")) {
		t.Fatal("redirected diagnostics lost")
	}
}

type finalViewOverlay struct {
	confirm
	input *pasteReader
}

func (o *finalViewOverlay) view(int, int) []string {
	if o.input.quitting.Load() {
		panic("test renderer failure")
	}
	return []string{"overlay ready"}
}

type failedFrame struct{ *terminalOutput }

func (f failedFrame) Write(b []byte) (int, error) {
	n, err := f.terminalOutput.Write(b)
	if err != nil {
		return n, err
	}
	return n, io.ErrShortWrite
}

func runFinalView(mode string) bool {
	in := &pasteReader{File: os.Stdin, prepare: true}
	out := &terminalOutput{File: os.Stdout}
	defer out.restore()
	defer in.stop()
	m := New(Options{Tenant: "global"}).(*model)
	defer m.shutdown()
	m.ov = &finalViewOverlay{input: in}
	p := newProgram(m, in, out)
	msg := tea.Quit()
	var want error
	switch mode {
	case "redirect":
		want = tea.ErrProgramPanic
	case "write error":
		tea.WithOutput(failedFrame{out})(p)
		want = io.ErrShortWrite
	case "interrupt":
		msg = tea.Interrupt()
		want = tea.ErrInterrupted
	}
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGTERM)
	defer signal.Stop(quit)
	go func() { <-quit; p.Send(msg) }()
	_, err := p.Run()
	return errors.Is(err, want)
}
