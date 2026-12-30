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
	guarded     bool
	socket      bool
	tty         bool
	drainStart  func() time.Time
	finalReport bool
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
	if !w.acquireGate() {
		return 0, runner.ErrOutputInterrupted
	}
	if w.tty || w.guarded {
		return w.writeGuarded(p)
	}
	return w.writeFile(p, false)
}

func (w *pipeWriter) acquireGate() bool {
	if w.tty && w.wait.Err() != nil && w.terminalRemaining() <= 0 {
		return false
	}
	select {
	case w.gate <- struct{}{}:
		return true
	default:
	}
	select {
	case w.gate <- struct{}{}:
		return true
	case <-w.wait.Done():
		return w.tty && w.waitTerminalGate()
	}
}

func (w *pipeWriter) writeFile(p []byte, stopOnCancel bool) (int, error) {
	defer func() { <-w.gate }()
	rc, err := w.file.SyscallConn()
	if err != nil {
		return 0, err
	}
	var n int
	var writeErr error
	if err := rc.Control(func(fd uintptr) {
		n, writeErr = w.write(int(fd), p, stopOnCancel)
	}); err != nil {
		return n, err
	}
	return n, writeErr
}

func (w *pipeWriter) pollWait() (time.Duration, bool) {
	if w.wait.Err() == nil {
		return 50 * time.Millisecond, false
	}
	if !w.tty {
		// Still try ready descriptors after grace, e.g. to report a timeout.
		return 0, true
	}
	// Killing ssh can consume all of the grace before buffered results
	// start printing. Both terminal streams share one deadline across chunks.
	return min(150*time.Millisecond, w.terminalRemaining()), true
}

func (w *pipeWriter) waitWritable(fds []unix.PollFd, stopOnCancel bool) (readyOnly bool, err error) {
	for {
		wait, final := w.pollWait()
		if wait < 0 {
			return false, runner.ErrOutputInterrupted
		}
		ready, err := unix.Poll(fds, int(wait.Milliseconds()))
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return false, err
		}
		if ready == 0 {
			if final {
				return false, runner.ErrOutputInterrupted
			}
			continue
		}
		// A reader can resume for the next host after the waiting caller
		// has already reported this host's timeout.
		if stopOnCancel && w.wait.Err() != nil {
			return false, runner.ErrOutputInterrupted
		}
		return wait == 0, nil
	}
}

func (w *pipeWriter) write(fd int, p []byte, stopOnCancel bool) (int, error) {
	// PIPE_BUF keeps pipe writes atomic. On blocking descriptors a larger
	// write could also stall after POLLOUT even without competing writers.
	pipeBuf := 512
	if runtime.GOOS == "linux" {
		pipeBuf = 4096
	}
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
	n := 0
	for n < len(p) {
		readyOnly, err := w.waitWritable(fds, stopOnCancel)
		if err != nil {
			return n, err
		}
		var k int
		if w.socket {
			k, err = unix.SendmsgN(fd, p[n:], nil, nil, unix.MSG_DONTWAIT)
		} else {
			k, err = unix.Write(fd, p[n:min(n+pipeBuf, len(p))])
		}
		if err == unix.EINTR || err == unix.EAGAIN {
			if readyOnly {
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
	timeout        time.Duration
	stdout, stderr io.Writer
	stop           func()
	failed         atomic.Bool
	drainStart     func() time.Time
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
		// Keep the real tty for ssh and scp, including their terminal detection.
		if p, ok := w.(*pipeWriter); ok && limit == 0 && p.tty {
			return p.file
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
	h := &hostOutput{ctx: ctx, timeout: timeout, stop: func() {}}
	var wait context.Context
	var stop context.CancelFunc
	if timeout > 0 && ctx.Err() == nil {
		var cancel context.CancelFunc
		h.ctx, cancel = context.WithTimeout(ctx, timeout)
		h.drainStart = sync.OnceValue(time.Now)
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

// runContext is runner.SignalContext, also canceled by a write to stdout or stderr
// whose reader is gone.
func runContext(stdout, stderr io.Writer) (context.Context, runStreams, func()) {
	ctx, stopSignals := runner.SignalContext()
	ctx, cancel := context.WithCancelCause(ctx)
	// Without Notify the Go runtime kills sx on EPIPE from stdout or stderr. The
	// signal must not cancel the run: writing to the stdin of an exited ssh
	// raises it too.
	sigpipe := make(chan os.Signal, 1)
	signal.Notify(sigpipe, syscall.SIGPIPE)
	wait, stopWait := runner.OutputContext(ctx)
	var opened []*os.File
	drainStart := sync.OnceValue(time.Now)
	wrap := func(w io.Writer, st os.FileInfo) *pipeWriter {
		f := w.(*os.File)
		pipe := st.Mode()&os.ModeNamedPipe != 0
		if private := reopenPipe(f, st); private != nil {
			opened = append(opened, private)
			f = private
		}
		return &pipeWriter{
			file: f, tty: st.Mode()&os.ModeCharDevice != 0, socket: st.Mode()&os.ModeSocket != 0,
			gate: make(chan struct{}, 1), drainStart: drainStart, guarded: pipe && f == w,
			wait: wait, stopWaiting: stopWait, cancel: cancel,
		}
	}
	streams := bindOutputs(stdout, stderr, wrap)
	return ctx, streams, func() {
		stopWait()
		for _, f := range opened {
			f.Close()
		}
		signal.Stop(sigpipe)
		cancel(nil)
		stopSignals()
	}
}

func bindOutputs(stdout, stderr io.Writer, wrap func(io.Writer, os.FileInfo) *pipeWriter) runStreams {
	streams := runStreams{stdout: stdout, stderr: stderr}
	so, se := pipeInfo(stdout), pipeInfo(stderr)
	if so != nil {
		streams.stdout = wrap(stdout, so)
	}
	if se == nil {
		return streams
	}
	// One writer makes exec use one pipe, which keeps the order for 2>&1.
	if so != nil && se.Mode()&os.ModeCharDevice == 0 && os.SameFile(so, se) {
		streams.stderr = streams.stdout
		return streams
	}
	e := wrap(stderr, se)
	// /dev/tty and the underlying terminal can have different inodes.
	if p, ok := streams.stdout.(*pipeWriter); ok && p.tty && e.tty {
		e.gate = p.gate
	}
	streams.stderr = e
	return streams
}

// pipeInfo returns nil unless w is a pipe, socket or terminal.
func pipeInfo(w io.Writer) os.FileInfo {
	f, ok := w.(*os.File)
	if !ok {
		return nil
	}
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	if st.Mode()&(os.ModeNamedPipe|os.ModeSocket) == 0 && !(st.Mode()&os.ModeCharDevice != 0 && term.IsTerminal(int(f.Fd()))) {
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
