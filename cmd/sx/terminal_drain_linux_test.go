package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/runner"
)

func TestTerminalDrainAfterSignal(t *testing.T) {
	for _, tc := range []struct {
		name  string
		size  int
		delay time.Duration
	}{
		{"active", 128 << 10, time.Millisecond},
		{"trickle", 2 << 20, 10 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			master, tty, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer master.Close()
			defer tty.Close()
			_, streams, stop := runContext(tty, tty)
			defer stop()
			// Killing an unresponsive ssh can use up the entire signal grace.
			streams.stdout.(*pipeWriter).stopWaiting()
			text := strings.Repeat("x", tc.size)
			done := make(chan error, 1)
			go func() {
				done <- writeJSONResults(streams.stdout, []runResult{{Host: "web1", Stdout: text}})
			}()
			var got bytes.Buffer
			read := make(chan struct{})
			go func() {
				defer close(read)
				time.Sleep(65 * time.Millisecond)
				var b [4096]byte
				for {
					n, err := master.Read(b[:])
					got.Write(b[:n])
					if err != nil {
						return
					}
					time.Sleep(tc.delay)
				}
			}()
			select {
			case err = <-done:
			case <-time.After(2 * time.Second):
				master.Close()
				<-done
				t.Fatal("terminal drain restarted for each chunk")
			}
			if err != nil {
				opts := runOptions{asJSON: true}
				opts.runExit(streams.stderr, nil, true, err)
			}
			tty.Close()
			<-read
			if tc.name == "trickle" {
				if err != runner.ErrOutputInterrupted {
					t.Fatalf("trickle: %v", err)
				}
				if !bytes.Contains(got.Bytes(), []byte("sx: output interrupted")) {
					t.Error("missing diagnostic after terminal drain deadline")
				}
				return
			}
			var rows []runResult
			if err != nil || json.Unmarshal(got.Bytes(), &rows) != nil || len(rows) != 1 || rows[0].Stdout != text {
				t.Fatalf("incomplete JSON: %d bytes, %v", got.Len(), err)
			}
		})
	}
}

func TestRunStoppedTerminal(t *testing.T) {
	dir := t.TempDir()
	stub := `#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
echo ready
exec sleep 15
`
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(stub), 0755); err != nil {
		t.Fatal(err)
	}
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRunFullPipe$")
	cmd.Env = append(os.Environ(), "HOME="+dir, "XDG_CONFIG_HOME="+dir, "XDG_STATE_HOME="+dir,
		"XDG_RUNTIME_DIR="+dir, "PATH="+dir+":"+os.Getenv("PATH"), "SX_TEST_PIPE_ARGS=run -t lab web1 -- report")
	cmd.Stderr = tty
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("ready: %q, %v", line, err)
	}
	if err := unix.IoctlSetInt(int(tty.Fd()), unix.TCXONC, unix.TCOOFF); err != nil {
		t.Fatal(err)
	}
	defer unix.IoctlSetInt(int(tty.Fd()), unix.TCXONC, unix.TCOON)
	start := time.Now()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if elapsed := time.Since(start); cmd.ProcessState.ExitCode() != 143 || elapsed >= 5*time.Second {
		t.Fatalf("exit: %v after %s", cmd.ProcessState, elapsed)
	}
}

func TestTerminalDiagnosticWaitsForGate(t *testing.T) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	ctx, streams, stop := runContext(tty, tty)
	defer stop()
	h := hostContext(ctx, time.Millisecond, streams.stdout, streams.stderr)
	defer h.stop()
	<-h.ctx.Done()
	h.stderr.(*pipeWriter).stopWaiting()
	gate := streams.stdout.(*pipeWriter).gate
	gate <- struct{}{}
	time.AfterFunc(10*time.Millisecond, func() { <-gate })
	const msg = "web1 | sx: timed out after 1s"
	if n, err := io.WriteString(h.stderr, msg); err != nil || n != len(msg) {
		t.Fatalf("write: %d, %v", n, err)
	}
	b := make([]byte, len(msg))
	if _, err := io.ReadFull(master, b); err != nil || string(b) != msg {
		t.Fatalf("diagnostic %q: %v", b, err)
	}
}

func TestTerminalGateWaitIsBounded(t *testing.T) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	_, streams, stop := runContext(tty, tty)
	defer stop()
	w := streams.stdout.(*pipeWriter)
	w.gate <- struct{}{}
	defer func() { <-w.gate }()
	w.stopWaiting()
	start := time.Now()
	for range 30 {
		for _, dst := range []io.Writer{streams.stderr, terminalReport(streams.stderr)} {
			if _, err := io.WriteString(dst, "x"); err != runner.ErrOutputInterrupted {
				t.Fatal(err)
			}
		}
		if time.Since(start) > time.Second {
			t.Fatal("gate deadline restarted after each write")
		}
	}
}
