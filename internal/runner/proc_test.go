package runner

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func startShell(t *testing.T, script string) *Proc {
	t.Helper()
	p, err := Start(Spec{Prog: "sh", Args: []string{"-c", script}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestSessionTerm checks that a session gets sx's TERM whatever the outer
// terminal is.
func TestSessionTerm(t *testing.T) {
	t.Setenv("TERM", "xterm-ghostty")
	var out bytes.Buffer
	p, err := Start(Spec{Prog: "sh", Args: []string{"-c", "echo term=$TERM"}, Out: NewSink(&out)})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	<-p.done
	if !strings.Contains(out.String(), "term=xterm-256color") {
		t.Fatalf("session output %q", out.String())
	}
}

// TestKillGracefulHUP checks that a process which exits on SIGHUP is not
// SIGKILLed. The signal it died of is checked, not the time it took, which
// a loaded machine can stretch past the grace period.
func TestKillGracefulHUP(t *testing.T) {
	// under nohup SIGHUP is ignored and children inherit that; sx itself
	// catches SIGHUP before it starts ssh, which gives ssh the default
	signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP)
	defer signal.Reset(syscall.SIGHUP)
	p := startShell(t, "sleep 30")
	defer p.Close()
	p.Kill()
	select {
	case <-p.done:
	case <-time.After(killGrace + 30*time.Second):
		t.Fatal("process was not reaped")
	}
	if p.code != 128+int(syscall.SIGHUP) {
		t.Fatalf("exit code %d, want %d (SIGHUP, not SIGKILL)", p.code, 128+int(syscall.SIGHUP))
	}
}

// TestKillSIGKILLAfterGrace checks that a process ignoring SIGHUP is
// SIGKILLed once the grace period elapses.
func TestKillSIGKILLAfterGrace(t *testing.T) {
	p := startShell(t, "trap '' HUP; sleep 30")
	defer p.Close()
	time.Sleep(100 * time.Millisecond) // let the trap install before HUP
	start := time.Now()
	p.Kill()
	select {
	case <-p.done:
	case <-time.After(killGrace + 30*time.Second):
		t.Fatal("process ignoring SIGHUP was never killed")
	}
	if d := time.Since(start); d < killGrace {
		t.Fatalf("killed too early after %v, expected to wait out the grace period", d)
	}
}

// TestKillTwice checks that calling Kill more than once does not panic and
// does not block.
func TestKillTwice(t *testing.T) {
	p := startShell(t, "trap '' HUP; sleep 30")
	defer p.Close()
	time.Sleep(100 * time.Millisecond)
	p.Kill()
	p.Kill()
	<-p.done
}

func TestKillFinishedGroup(t *testing.T) {
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)

	p := startShell(t, "exit 0")
	<-p.done
	p.Close()
	// Model a recycled group ID using a separate shell started by this test.
	other := startShell(t, "read -r line; exit 42")
	defer other.Close()
	p.cmd.Process.Pid = other.cmd.Process.Pid
	p.Kill()
	if p.signalGroup(syscall.SIGKILL) {
		t.Fatal("sent a late SIGKILL")
	}
	_, _ = other.pty.Write([]byte("go\n"))
	select {
	case <-other.done:
		if other.code != 42 {
			t.Fatalf("unrelated shell exited with %d", other.code)
		}
	case <-time.After(5 * time.Second):
		other.Kill()
		t.Fatal("unrelated shell did not exit")
	}
}

// TestExecTimeout checks that Exec stops a program that runs too long, also
// when a child keeps its output pipe open, and returns ErrTimeout.
func TestExecTimeout(t *testing.T) {
	old := timeoutGrace
	timeoutGrace = 200 * time.Millisecond
	t.Cleanup(func() { timeoutGrace = old })
	for _, script := range []string{"echo started; exec sleep 30", "echo started; sleep 30 & wait"} {
		var out bytes.Buffer
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		code, err := Exec(ctx, Spec{Prog: "sh", Args: []string{"-c", script}}, nil, &out, &out)
		cancel()
		if code != ExitTimeout || err != ErrTimeout || out.String() != "started\n" {
			t.Errorf("%q: exit %d, %v, output %q", script, code, err, out.String())
		}
		if d := time.Since(start); d > 20*time.Second {
			t.Errorf("%q: took %s", script, d)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	code, err := Exec(ctx, Spec{Prog: "sh", Args: []string{"-c", "exit 3"}}, nil, nil, nil)
	if code != 3 || err != nil {
		t.Errorf("in time: exit %d, %v", code, err)
	}
}

// TestExecInterrupted checks that Exec stops a program that ignores the signal
// or leaves a child on its output pipe, and starts nothing after the signal.
func TestExecInterrupted(t *testing.T) {
	old := timeoutGrace
	timeoutGrace = 200 * time.Millisecond
	t.Cleanup(func() { timeoutGrace = old })
	for script, want := range map[string]int{
		"trap '' TERM; echo started; while :; do sleep 0.05; done": 128 + int(syscall.SIGKILL),
		"echo started; sleep 30 & wait":                            128 + int(syscall.SIGTERM),
	} {
		ctx, stop := SignalContext()
		out := make(chanWriter, 8)
		go func() {
			<-out
			_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		}()
		start := time.Now()
		code, err := Exec(ctx, Spec{Prog: "sh", Args: []string{"-c", script}}, nil, out, nil)
		if code != want || err != ErrInterrupted {
			t.Errorf("%q: exit %d, %v, want %d", script, code, err, want)
		}
		if d := time.Since(start); d > 20*time.Second {
			t.Errorf("%q: took %s", script, d)
		}
		if _, err := Exec(ctx, Spec{Prog: "sh", Args: []string{"-c", "echo again"}}, nil, out, nil); err != ErrNotRun || len(out) != 0 {
			t.Errorf("after the signal: %v, %d writes", err, len(out))
		}
		stop()
	}
}

func TestExecGroupInterrupted(t *testing.T) {
	ctx, stop := SignalContext()
	defer stop()
	const script = `trap 'exit 255' TERM; kill -TERM "$PPID"; while :; do sleep 0.05; done`
	spec := Spec{Prog: "sh", Args: []string{"-c", script}}
	code, err := Exec(ctx, spec, nil, nil, nil)
	if code != 255 || err != ErrInterrupted {
		t.Fatalf("exit %d, %v, want 255 and ErrInterrupted", code, err)
	}
}

type chanWriter chan struct{}

func (c chanWriter) Write(p []byte) (int, error) {
	c <- struct{}{}
	return len(p), nil
}

func TestExecDeadlineDuringWrite(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	r, w := io.Pipe()
	defer r.Close()
	go func() {
		<-ctx.Done()
		io.Copy(io.Discard, r)
	}()
	code, err := Exec(ctx, Spec{Prog: "sh", Args: []string{"-c", "echo last >&2"}}, nil, nil, w)
	w.Close()
	if code != ExitTimeout || err != ErrTimeout {
		t.Fatalf("exit %d, %v", code, err)
	}
}

func TestExecIdlePipe(t *testing.T) {
	old := timeoutGrace
	timeoutGrace = 100 * time.Millisecond
	t.Cleanup(func() { timeoutGrace = old })
	for _, interrupt := range []bool{false, true} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		// Keep both streams open until the test releases the child.
		s := Spec{Prog: "sh", Args: []string{"-c", "exec 3<&0; read line <&3 & echo out; echo err >&2; exit 255"}}
		guard := time.AfterFunc(15*time.Second, func() { w.Close() })
		var ctx context.Context
		var stop func()
		if interrupt {
			c, cancel := context.WithCancelCause(t.Context())
			ctx = c
			timer := time.AfterFunc(time.Second, func() { cancel(signalError{syscall.SIGTERM}) })
			stop = func() { timer.Stop(); cancel(nil) }
		} else {
			ctx, stop = context.WithTimeout(t.Context(), time.Second)
		}
		var out bytes.Buffer
		code, err := Exec(ctx, s, r, &out, &out)
		r.Close()
		// Darwin needs an event mask to report a hangup. POLLOUT would
		// also wake for a writable pipe while the reader is still alive.
		fds := []unix.PollFd{{Fd: int32(w.Fd()), Events: unix.POLLIN}}
		for {
			_, err := unix.Poll(fds, 1000)
			if err == unix.EINTR {
				continue
			}
			if err != nil || fds[0].Revents&(unix.POLLERR|unix.POLLHUP) == 0 {
				t.Errorf("jump still holds stdin: %v, %v", fds, err)
			}
			break
		}
		w.Close()
		if !guard.Stop() || ctx.Err() == nil || code != 255 || err != nil || out.String() != "out\nerr\n" {
			t.Errorf("interrupt %v: context %v, exit %d, %v, output %q", interrupt, ctx.Err(), code, err, out.String())
		}
		stop()
	}
}
