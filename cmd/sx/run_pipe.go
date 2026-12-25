package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/runner"
)

// Copies for different hosts share the gate but have independent wait limits.
type pipeWriter struct {
	file        *os.File
	socket      bool
	gate        chan struct{}
	wait        context.Context
	stopWaiting context.CancelFunc
	host        *hostOutput
	cancel      context.CancelCauseFunc
}

func (w *pipeWriter) Write(p []byte) (int, error) {
	n, err := w.writeLocked(p)
	if errors.Is(err, syscall.EPIPE) {
		w.cancel(err)
	}
	// A line or a partial UTF-8 character can be flushed after Exec returns.
	if w.host != nil && (err != nil || w.host.ctx.Err() == context.DeadlineExceeded) {
		w.host.failed.Store(true)
	}
	return n, err
}

func (w *pipeWriter) writeLocked(p []byte) (int, error) {
	select {
	case w.gate <- struct{}{}:
	default:
		select {
		case w.gate <- struct{}{}:
		case <-w.wait.Done():
			return 0, runner.ErrOutputInterrupted
		}
	}
	defer func() { <-w.gate }()
	rc, err := w.file.SyscallConn()
	if err != nil {
		return 0, err
	}
	var n int
	var writeErr error
	if err := rc.Control(func(fd uintptr) {
		n, writeErr = w.write(int(fd), p)
	}); err != nil {
		return n, err
	}
	return n, writeErr
}

func (w *pipeWriter) write(fd int, p []byte) (int, error) {
	// O_NONBLOCK would change the caller's descriptor too. After POLLOUT
	// stay within Linux PIPE_BUF or the POSIX minimum elsewhere.
	pipeBuf := 512
	if runtime.GOOS == "linux" {
		pipeBuf = 4096
	}
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
	n := 0
	for n < len(p) {
		// Still try ready descriptors after grace, e.g. to report a timeout.
		ms := 50
		if w.wait.Err() != nil {
			ms = 0
		}
		ready, err := unix.Poll(fds, ms)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return n, err
		}
		if ready == 0 {
			if ms == 0 {
				return n, runner.ErrOutputInterrupted
			}
			continue
		}
		var k int
		if w.socket {
			k, err = unix.SendmsgN(fd, p[n:], nil, nil, unix.MSG_DONTWAIT)
		} else {
			k, err = unix.Write(fd, p[n:min(n+pipeBuf, len(p))])
		}
		if err == unix.EINTR || err == unix.EAGAIN {
			if ms == 0 {
				return n, runner.ErrOutputInterrupted
			}
			continue
		}
		if err != nil {
			return n, err
		}
		n += k
	}
	return n, nil
}

type hostOutput struct {
	ctx            context.Context
	stdout, stderr io.Writer
	stop           func()
	failed         atomic.Bool
	firstError     sync.Once
	writeErr       error
}

// Returning a destination error to io.Copy closes the child's output pipe early.
// Keep draining that stream while the other one can still deliver output.
type streamWriter struct {
	mu   sync.Mutex // -M uses two copiers even for 2>&1
	dst  io.Writer
	host *hostOutput
}

func (w *streamWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.dst.Write(p)
	if errors.Is(err, runner.ErrOutputInterrupted) {
		return n, err
	}
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.host.firstError.Do(func() { w.host.writeErr = err })
		w.dst = io.Discard
	}
	return len(p), nil
}

func (h *hostOutput) streams(limit int64) (io.Writer, io.Writer) {
	wrap := func(w io.Writer) io.Writer {
		if f, ok := w.(*os.File); ok && limit == 0 && term.IsTerminal(int(f.Fd())) {
			return f
		}
		return &streamWriter{dst: w, host: h}
	}
	out := wrap(h.stdout)
	if sameOutput(h.stdout, h.stderr) {
		return out, out
	}
	return out, wrap(h.stderr)
}

// Without a cap, one writer makes the runner use one pipe, preserving
// the order of writes to a file redirected with 2>&1.
func sameOutput(a, b io.Writer) bool {
	if a != nil && reflect.ValueOf(a).Comparable() && a == b {
		return true
	}
	f, ok := a.(*os.File)
	g, ok2 := b.(*os.File)
	if !ok || !ok2 {
		return false
	}
	x, err := f.Stat()
	if err != nil || !x.Mode().IsRegular() {
		return false
	}
	y, err := g.Stat()
	return err == nil && os.SameFile(x, y)
}

// The host deadline covers the probe, ssh and the final buffered text line.
// Captured results use the original run writers.
func hostContext(ctx context.Context, timeout time.Duration, stdout, stderr io.Writer) *hostOutput {
	h := &hostOutput{ctx: ctx, stop: func() {}}
	var wait context.Context
	var stop context.CancelFunc
	if timeout > 0 && ctx.Err() == nil {
		var cancel context.CancelFunc
		h.ctx, cancel = context.WithTimeout(ctx, timeout)
		wait, stop = runner.OutputContext(h.ctx)
		h.stop = func() { stop(); cancel() }
	}
	bind := func(w io.Writer) io.Writer {
		p, ok := w.(*pipeWriter)
		if !ok {
			return w
		}
		clone := *p
		clone.host = h
		if wait != nil {
			clone.wait, clone.stopWaiting = wait, stop
		}
		return &clone
	}
	h.stdout, h.stderr = bind(stdout), bind(stderr)
	if p, ok := stdout.(*pipeWriter); ok && p == stderr {
		h.stderr = h.stdout
	}
	return h
}

func (h *hostOutput) result(code int, err error) (int, error) {
	if h.failed.Load() && (err == nil || errors.Is(err, runner.ErrInterrupted)) {
		switch h.ctx.Err() {
		case context.DeadlineExceeded:
			return runner.ExitTimeout, runner.ErrTimeout
		case context.Canceled:
			if code == 0 {
				return 1, runner.ErrOutputInterrupted
			}
		}
	}
	return code, err
}

// runContext is runner.SignalContext, also canceled by a write to out or errOut
// whose reader is gone.
func runContext(stdout, stderr io.Writer) (ctx context.Context, out, errOut io.Writer, stop func()) {
	ctx, stopSignals := runner.SignalContext()
	ctx, cancel := context.WithCancelCause(ctx)
	// Without Notify the Go runtime kills sx on EPIPE from stdout or stderr. The
	// signal must not cancel the run: writing to the stdin of an exited ssh
	// raises it too.
	sigpipe := make(chan os.Signal, 1)
	signal.Notify(sigpipe, syscall.SIGPIPE)
	wait, stopWait := runner.OutputContext(ctx)
	wrap := func(w io.Writer, st os.FileInfo) io.Writer {
		return &pipeWriter{
			file: w.(*os.File), socket: st.Mode()&os.ModeSocket != 0,
			gate: make(chan struct{}, 1), wait: wait, stopWaiting: stopWait, cancel: cancel,
		}
	}
	out, errOut = stdout, stderr
	so, se := pipeInfo(stdout), pipeInfo(stderr)
	if so != nil {
		out = wrap(stdout, so)
	}
	if se != nil {
		errOut = wrap(stderr, se)
		// One writer makes exec use one pipe, which keeps the order for 2>&1.
		if so != nil && os.SameFile(so, se) {
			errOut = out
		}
	}
	return ctx, out, errOut, func() {
		stopWait()
		signal.Stop(sigpipe)
		cancel(nil)
		stopSignals()
	}
}

// pipeInfo returns nil unless w is a pipe or a socket.
func pipeInfo(w io.Writer) os.FileInfo {
	f, ok := w.(*os.File)
	if !ok {
		return nil
	}
	st, err := f.Stat()
	if err != nil || st.Mode()&(os.ModeNamedPipe|os.ModeSocket) == 0 {
		return nil
	}
	return st
}

func closedPipe(ctx context.Context) error {
	if err := context.Cause(ctx); errors.Is(err, syscall.EPIPE) {
		return err
	}
	return nil
}
