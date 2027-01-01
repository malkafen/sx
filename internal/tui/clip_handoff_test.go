package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/ttyio"
)

const copyTestRun = "-test.run=^TestClipboardHandoff$"

func TestClipboardHandoff(t *testing.T) {
	switch os.Getenv("SX_TEST_CLIP_HANDOFF") {
	case "foreground":
		t.Setenv("PATH", os.Getenv("SX_TEST_CLIP_BIN"))
		t.Setenv("TMUX", "")
		if copyText("sample") != nil {
			os.Exit(1)
		}
		os.Exit(0)
	case "background":
		if !ttyio.Background(int(os.Stdout.Fd())) {
			fmt.Fprintln(os.Stderr, "copy process is not in the background")
			os.Exit(2)
		}
		t.Setenv("PATH", os.Getenv("SX_TEST_CLIP_BIN"))
		t.Setenv("TMUX", "")
		if err := copyText("sample"); err != io.ErrClosedPipe {
			fmt.Fprintln(os.Stderr, "background copy:", err)
			os.Exit(1)
		}
		checkCopyFallback(t)
		os.Exit(0)
	case "supervisor":
		superviseCopy(t)
		return
	}
	for _, mode := range []string{"-tostop", "tostop"} {
		t.Run(mode, func(t *testing.T) { checkCopyHandoff(t, mode) })
	}
}

func checkCopyHandoff(t *testing.T, mode string) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	stty := exec.Command("stty", mode)
	stty.Stdin = tty
	if out, err := stty.CombinedOutput(); err != nil {
		t.Fatalf("stty: %v, %s", err, out)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], copyTestRun)
	cmd.Env = append(os.Environ(), "SX_TEST_CLIP_HANDOFF=supervisor", "SX_TEST_CLIP_BIN="+t.TempDir())
	cmd.Stdin = tty
	cmd.ExtraFiles = []*os.File{master}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("supervisor: %v, %s", err, out)
	}
}

func checkCopyOutput(t *testing.T, master *os.File) {
	t.Helper()
	fds := []unix.PollFd{{Fd: int32(master.Fd()), Events: unix.POLLIN}}
	for {
		n, err := unix.Poll(fds, 0)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			var buf [128]byte
			n, err := master.Read(buf[:])
			t.Errorf("background terminal output: %q, %v", buf[:n], err)
		}
		return
	}
}

func checkCopyFallback(t *testing.T) {
	t.Helper()
	t.Setenv("DISPLAY", "dummy")
	t.Setenv("WAYLAND_DISPLAY", "")
	const stub = `#!/bin/sh
IFS= read -r data || :
[ "$data" = sample ]
`
	for _, tool := range []string{"pbcopy", "xclip"} {
		if err := os.WriteFile(os.Getenv("SX_TEST_CLIP_BIN")+"/"+tool, []byte(stub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := copyText("sample"); err != nil {
		t.Fatalf("clipboard fallback: %v", err)
	}
}

func superviseCopy(t *testing.T) {
	master := os.NewFile(3, "master")
	defer master.Close()
	checkForegroundCopy(t, master)
	t.Setenv("SX_TEST_CLIP_HANDOFF", "background")
	child, err := os.StartProcess(os.Args[0], []string{os.Args[0], copyTestRun}, &os.ProcAttr{
		Files: []*os.File{nil, os.Stdin, os.Stderr},
		Sys:   &syscall.SysProcAttr{Setpgid: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer child.Release()
	var status syscall.WaitStatus
	for {
		_, err = syscall.Wait4(child.Pid, &status, syscall.WUNTRACED, nil)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil || status.Stopped() {
		_ = child.Kill()
		_, _ = child.Wait()
		if err != nil {
			t.Fatal(err)
		}
		t.Fatalf("background copy stopped: %v (signal %d)", status.StopSignal(), status.StopSignal())
	}
	checkCopyOutput(t, master)
	if !status.Exited() || status.ExitStatus() != 0 {
		t.Fatalf("background copy: status %v", status)
	}
}

func checkForegroundCopy(t *testing.T, master *os.File) {
	t.Helper()
	t.Setenv("SX_TEST_CLIP_HANDOFF", "foreground")
	cmd := exec.Command(os.Args[0], copyTestRun)
	cmd.Stdout, cmd.Stderr = os.Stdin, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if got := terminalUntil(t, master, "\a"); got != "\x1b]52;c;c2FtcGxl\a" {
		t.Fatalf("foreground output: %q", got)
	}

}
