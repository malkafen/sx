package askpass

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// terminal is the askpass client running with a pty as its terminal; its
// answer goes to stdout, apart from the terminal, as ssh reads it.
type terminal struct {
	t    *testing.T
	cmd  *exec.Cmd
	ptmx *os.File
	out  bytes.Buffer
	done chan struct{} // the client exited
	read chan struct{} // the pty was read to its end
	code int

	mu  sync.Mutex
	scr bytes.Buffer
}

func onTerminal(t *testing.T, prompt, kind string) *terminal {
	t.Helper()
	cmd := exec.Command(os.Args[0], prompt)
	cmd.Env = append(os.Environ(), "SSH_ASKPASS_PROMPT="+kind)
	tm := &terminal{t: t, cmd: cmd, done: make(chan struct{}), read: make(chan struct{})}
	cmd.Stdout = &tm.out
	ptmx, err := pty.Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	tm.ptmx = ptmx
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-tm.done
		ptmx.Close()
	})
	go func() {
		defer close(tm.read)
		b := make([]byte, 1024)
		for {
			n, err := ptmx.Read(b)
			tm.mu.Lock()
			tm.scr.Write(b[:n])
			tm.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() {
		_ = cmd.Wait()
		tm.code = cmd.ProcessState.ExitCode()
		close(tm.done)
	}()
	tm.waitFor("prompt "+prompt, func() bool { return strings.Contains(tm.screen(), strings.TrimSpace(prompt)) })
	return tm
}

func (tm *terminal) screen() string {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.scr.String()
}

func (tm *terminal) waitFor(what string, cond func() bool) {
	tm.t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	tm.t.Fatalf("no %s on the terminal: %q", what, tm.screen())
}

// echoOff reports whether the terminal no longer echoes what is typed.
func (tm *terminal) echoOff() bool {
	off := false
	rc, err := tm.ptmx.SyscallConn()
	if err != nil {
		tm.t.Fatal(err)
	}
	_ = rc.Control(func(fd uintptr) {
		if st, err := unix.IoctlGetTermios(int(fd), unix.TCGETS); err == nil {
			off = st.Lflag&unix.ECHO == 0
		}
	})
	return off
}

// typeIn types s and waits for the client to exit.
func (tm *terminal) typeIn(s string) (stdout, screen string, code int) {
	tm.t.Helper()
	if _, err := tm.ptmx.Write([]byte(s)); err != nil {
		tm.t.Fatal(err)
	}
	select {
	case <-tm.done:
	case <-time.After(30 * time.Second):
		tm.t.Fatalf("the client did not exit after %q", s)
	}
	<-tm.read
	return tm.out.String(), tm.screen(), tm.code
}

// TestClientMainTerminal: prompts the TUI does not take are asked on the
// terminal.
func TestClientMainTerminal(t *testing.T) {
	start(t, nil, func(Prompt) (string, bool, bool) { return "", false, false })

	tm := onTerminal(t, "deploy@192.0.2.10's password: ", "")
	tm.waitFor("echo off", tm.echoOff)
	if out, scr, code := tm.typeIn("typed-secret\n"); code != 0 || out != "typed-secret\n" || strings.Contains(scr, "typed-secret") {
		t.Fatalf("password: exit %d, output %q, screen %q", code, out, scr)
	}

	tm = onTerminal(t, "Are you sure you want to continue connecting (yes/no/[fingerprint])? ", "")
	if out, _, code := tm.typeIn("yes\n"); code != 0 || out != "yes\n" {
		t.Fatalf("host key: exit %d, output %q", code, out)
	}

	for in, want := range map[string]int{"y\n": 0, "YES\n": 0, "n\n": 1, "\n": 1, "maybe\n": 1} {
		tm := onTerminal(t, "Allow use of key /k?", "confirm")
		if out, scr, code := tm.typeIn(in); code != want || out != "" || !strings.Contains(scr, "Allow use of key /k? [y/N]") {
			t.Errorf("confirm %q: exit %d, want %d; output %q, screen %q", in, code, want, out, scr)
		}
	}
}

// TestClientMainNoticeTerminal: a notice ("touch your security key") stays
// on the terminal until ssh kills the askpass when it is done.
func TestClientMainNoticeTerminal(t *testing.T) {
	start(t, nil, func(Prompt) (string, bool, bool) { return "", false, false })
	tm := onTerminal(t, "Confirm user presence for key ED25519-SK SHA256:x", "none")
	select {
	case <-tm.done:
		t.Fatalf("the notice exited on its own: exit %d, screen %q", tm.code, tm.screen())
	case <-time.After(300 * time.Millisecond):
	}
	if err := tm.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-tm.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the notice ignored SIGTERM")
	}
	<-tm.read
	if !killedOK(tm.cmd.ProcessState) || strings.Contains(tm.screen(), "fatal error") {
		t.Fatalf("%v, screen %q", tm.cmd.ProcessState, tm.screen())
	}
}

// killedOK: the askpass ended by SIGTERM cleanly, or was killed by it
// before it started to wait for it.
func killedOK(st *os.ProcessState) bool {
	ws, _ := st.Sys().(syscall.WaitStatus)
	return st.ExitCode() == 0 || ws.Signaled() && ws.Signal() == syscall.SIGTERM
}

// TestClientMainNoticeTUI: a notice the TUI shows keeps the askpass running
// until ssh kills it, without a word on ssh's stderr.
func TestClientMainNoticeTUI(t *testing.T) {
	start(t, nil, func(Prompt) (string, bool, bool) { return "", true, true })
	cmd := exec.Command(os.Args[0], "Confirm user presence for key ED25519-SK SHA256:x")
	cmd.Env = append(os.Environ(), "SSH_ASKPASS_PROMPT=none")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
		t.Fatalf("the notice exited on its own: %v, output %q", cmd.ProcessState, out.String())
	case <-time.After(300 * time.Millisecond):
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the notice ignored SIGTERM")
	}
	if !killedOK(cmd.ProcessState) || out.Len() != 0 {
		t.Fatalf("%v, output %q", cmd.ProcessState, out.String())
	}
}
