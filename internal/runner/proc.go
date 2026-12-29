package runner

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/askpass"
)

// Spec describes one ssh invocation.
type Spec struct {
	Prog       string // ssh
	Args       []string
	Creds      []askpass.Cred
	Ask        askpass.AskFunc
	Rows, Cols int
	Out        *Sink // pty output; nil: discarded until Attach
	Local      bool  // a local shell: no askpass, ssh inside it asks on its terminal
}

// ErrTimeout is returned by Exec, with ExitTimeout, when the deadline expires.
var ErrTimeout = errors.New("timed out")

// ErrNotRun is returned by Exec when a signal came before the program started.
var ErrNotRun = errors.New("not run: interrupted")

// ErrInterrupted means the program died from a signal or exited 255 after
// Exec sent it a signal. The remote command may or may not have run.
var ErrInterrupted = errors.New("interrupted")

// ExitTimeout is the exit code of a program stopped by the deadline, as of
// timeout(1).
const ExitTimeout = 124

// timeoutGrace is how long Exec waits after a timeout or an interruption
// before SIGKILL and closing the output pipes.
var timeoutGrace = 2 * time.Second

// killGrace is how long Kill waits after SIGHUP before SIGKILL.
const killGrace = 500 * time.Millisecond

// Proc is ssh running on a pty owned by sx. Its output is collected until
// the terminal is attached, so nothing reaches the screen during login.
type Proc struct {
	cmd      *exec.Cmd
	pty      *os.File
	srv      *askpass.Server
	out      *Sink
	done     chan struct{}
	outEOF   chan struct{}
	code     int
	err      error
	killOnce sync.Once
}

// sessionTerm is the TERM of every session: its output is interpreted by sx's
// own emulator, not by the outer terminal (whose TERM, e.g. xterm-ghostty,
// remote hosts often lack in terminfo).
const sessionTerm = "xterm-256color"

func sessionEnv(env []string) []string {
	out := make([]string, 0, len(env)+1)
	for _, e := range env {
		if !strings.HasPrefix(e, "TERM=") {
			out = append(out, e)
		}
	}
	return append(out, "TERM="+sessionTerm)
}

type signalError struct{ syscall.Signal }

func (e signalError) Error() string { return e.String() }

// SignalContext returns a context canceled by the first SIGINT, SIGTERM or
// SIGHUP. Exec passes that signal on to its program. Later signals are ignored
// until stop, so sx outlives the program and removes the askpass socket. stop
// restores the default handling and cancels the context.
func SignalContext() (ctx context.Context, stop func()) {
	ctx, cancel := context.WithCancelCause(context.Background())
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		select {
		case v := <-sig:
			cancel(signalError{v.(syscall.Signal)})
		case <-ctx.Done():
		}
	}()
	return ctx, func() {
		signal.Stop(sig)
		cancel(nil)
	}
}

// Exec runs s.Prog on stdin, stdout and stderr with sx as
// its askpass program and returns its exit code. The outer TERM is kept: the
// outer terminal shows the output. At the deadline the program gets SIGTERM,
// then SIGKILL, and Exec returns ErrTimeout. When a SignalContext is canceled
// the program gets its signal, then SIGKILL; ErrNotRun means it never started.
func Exec(ctx context.Context, s Spec, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return ExitTimeout, ErrTimeout
	case context.Canceled:
		return 1, ErrNotRun
	}
	self, err := os.Executable()
	if err != nil {
		return 1, err
	}
	srv, err := askpass.Start(s.Creds, s.Ask)
	if err != nil {
		return 1, err
	}
	defer srv.Close()
	cmd := exec.CommandContext(ctx, s.Prog, s.Args...)
	// WaitDelay bounds escalation and os/exec's stdin copy only.
	cmd.WaitDelay = timeoutGrace
	// SIGTTIN and Ctrl+Z must stop the whole shell job so fg resumes it.
	state := execState{killGroup: !term.IsTerminal(int(os.Stdin.Fd()))}
	if state.killGroup {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	cmd.Cancel = func() error { return state.cancel(ctx, cmd) }
	cmd.Env = append(os.Environ(), srv.Env(self)...)
	cmd.Stdin = stdin
	pipes, err := startWithOutput(ctx, cmd, stdout, stderr)
	if err != nil {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return ExitTimeout, ErrTimeout
		case errors.Is(err, context.Canceled):
			return 1, ErrNotRun
		}
		return 1, err
	}
	err = state.wait(ctx, cmd, pipes)
	return execResult(ctx, err, pipes, state.timedOut, state.sentSignal)
}

type execState struct {
	killGroup            bool
	exited               atomic.Bool
	mu                   sync.Mutex
	reaping              bool
	timedOut, sentSignal bool
	cleanup              func()
}

func (e *execState) cancel(ctx context.Context, cmd *exec.Cmd) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.exited.Load() {
		return os.ErrProcessDone
	}
	sig := syscall.SIGTERM
	if s, ok := context.Cause(ctx).(signalError); ok {
		sig = s.Signal
	}
	var err error
	if e.killGroup && !e.reaping {
		err = syscall.Kill(-cmd.Process.Pid, sig)
		if err == syscall.ESRCH {
			return os.ErrProcessDone
		}
	} else {
		if !e.reaping {
			e.cleanup = terminalCleanup(cmd.Process.Pid)
		}
		err = cmd.Process.Signal(sig)
	}
	e.sentSignal = err == nil
	e.timedOut = ctx.Err() == context.DeadlineExceeded && !errors.Is(err, os.ErrProcessDone)
	return err
}

func (e *execState) wait(ctx context.Context, cmd *exec.Cmd, pipes []*outputPipe) error {
	var wg sync.WaitGroup
	for _, p := range pipes {
		wg.Go(func() { p.copy(ctx, &e.exited) })
	}
	// Keep the leader waitable until the last group signal. Reaping it
	// earlier would allow its ID to be reused during a slow drain.
	waitErr := waitForExit(cmd.Process.Pid)
	e.mu.Lock()
	e.reaping = true
	e.exited.Store(waitErr == nil)
	e.mu.Unlock()
	if e.killGroup && waitErr == nil {
		if ctx.Err() == nil && slices.ContainsFunc(pipes, (*outputPipe).hasWriter) {
			wg.Wait()
		}
		if ctx.Err() != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}
	err := cmd.Wait()
	if e.cleanup != nil {
		e.cleanup()
	}
	e.exited.Store(true)
	wg.Wait()
	return err
}

func execResult(ctx context.Context, err error, pipes []*outputPipe, timedOut, sentSignal bool) (int, error) {
	// Wait returns Canceled if the program exited 0 after the signal.
	if errors.Is(err, exec.ErrWaitDelay) || errors.Is(err, context.Canceled) {
		err = nil
	}
	if timedOut {
		return ExitTimeout, ErrTimeout
	}
	for _, p := range pipes {
		if p.late && ctx.Err() != context.Canceled {
			return ExitTimeout, ErrTimeout
		}
		if err == nil {
			err = p.err
		}
	}
	return commandExit(err, sentSignal)
}

func commandExit(err error, sentSignal bool) (int, error) {
	code, signaled, err := exitCode(err)
	// After login OpenSSH catches the signal and exits 255.
	if signaled || code == 255 && sentSignal {
		return code, ErrInterrupted
	}
	return code, err
}

// Start launches ssh on a new pty with sx as its askpass program.
func Start(s Spec) (*Proc, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(s.Prog, s.Args...)
	cmd.Env = sessionEnv(os.Environ())
	var srv *askpass.Server
	if !s.Local {
		if srv, err = askpass.Start(s.Creds, s.Ask); err != nil {
			return nil, err
		}
		cmd.Env = append(cmd.Env, srv.Env(self)...)
	}
	ptmx, err := pty.StartWithSize(cmd, size(s.Rows, s.Cols))
	if err != nil {
		if srv != nil {
			srv.Close()
		}
		return nil, err
	}
	if s.Out == nil {
		s.Out = NewSink(nil)
	}
	p := &Proc{cmd: cmd, pty: ptmx, srv: srv, out: s.Out,
		done: make(chan struct{}), outEOF: make(chan struct{})}
	go func() {
		_, _ = io.Copy(p.out, ptmx)
		close(p.outEOF)
	}()
	go func() {
		p.code, _, p.err = exitCode(cmd.Wait())
		// children (ProxyJump, askpass) may keep the pty open a little longer
		select {
		case <-p.outEOF:
		case <-time.After(500 * time.Millisecond):
		}
		close(p.done)
	}()
	return p, nil
}

func size(rows, cols int) *pty.Winsize {
	if rows <= 0 || cols <= 0 {
		rows, cols = 24, 80
	}
	return &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}
}

// Done is closed when ssh has exited.
func (p *Proc) Done() <-chan struct{} { return p.done }

// PasswordAnswers describes the password prompts handled by askpass.
type PasswordAnswers struct {
	Stored int    // number of prompts answered from stored passwords
	Typed  string // last password entered by the user, if any
}

// Result returns the exit code, password answers and wait error. Call after Done.
func (p *Proc) Result() (int, PasswordAnswers, error) {
	if p.srv == nil {
		return p.code, PasswordAnswers{}, p.err
	}
	return p.code, PasswordAnswers{Stored: p.srv.Answered(), Typed: p.srv.Typed()}, p.err
}

// Close releases the pty and the askpass server. Call after Done.
func (p *Proc) Close() {
	if p.srv != nil {
		p.srv.Close()
	}
	p.pty.Close()
}

// Resize sets the terminal size of the pty.
func (p *Proc) Resize(rows, cols int) { _ = pty.Setsize(p.pty, size(rows, cols)) }

// Kill asks ssh to stop by sending SIGHUP to its process group (ssh exits
// on its own) and only SIGKILLs the group if it is still around after a
// short grace period. Non-blocking; safe to call more than once and after
// ssh has already exited.
func (p *Proc) Kill() {
	p.killOnce.Do(func() {
		if p.cmd.Process == nil || !p.signalGroup(syscall.SIGHUP) {
			return
		}
		go func() {
			select {
			case <-p.done:
			case <-time.After(killGrace):
				p.signalGroup(syscall.SIGKILL)
			}
		}()
	})
}

// A finished pane can outlive its process group ID. The timer and Done
// can also become ready together, so check Done before either signal.
func (p *Proc) signalGroup(sig syscall.Signal) bool {
	select {
	case <-p.done:
		return false
	default:
		return syscall.Kill(-p.cmd.Process.Pid, sig) == nil
	}
}

// Attach sends the collected and all further output to w and returns a
// writer for the user's input.
func (p *Proc) Attach(w io.Writer) io.Writer {
	p.out.Attach(w)
	return p.pty
}

// NewSink returns a Sink that also copies everything before Attach to pending.
func NewSink(pending io.Writer) *Sink { return &Sink{pending: pending} }

// Sink buffers output until a terminal is attached.
type Sink struct {
	mu      sync.Mutex
	pending io.Writer // also gets everything before attach (may be nil)
	buf     bytes.Buffer
	w       io.Writer
}

const sinkMax = 256 << 10

func (s *Sink) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.w != nil {
		_, _ = s.w.Write(b)
		return len(b), nil
	}
	if s.pending != nil {
		_, _ = s.pending.Write(b)
	}
	s.buf.Write(b)
	if s.buf.Len() > sinkMax {
		s.buf.Next(s.buf.Len() - sinkMax)
	}
	return len(b), nil
}

// Attach writes the buffered output to w and forwards everything after.
func (s *Sink) Attach(w io.Writer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = w.Write(s.buf.Bytes())
	s.buf.Reset()
	s.w = w
}
