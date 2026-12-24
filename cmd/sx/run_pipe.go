package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/malkafen/sx/internal/runner"
)

// pipeWriter cancels the run when the reader of the pipe is gone.
type pipeWriter struct {
	io.Writer
	cancel context.CancelCauseFunc
}

func (w *pipeWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if errors.Is(err, syscall.EPIPE) {
		w.cancel(err)
	}
	return n, err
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
	out, errOut = stdout, stderr
	so, se := pipeInfo(stdout), pipeInfo(stderr)
	if so != nil {
		out = &pipeWriter{stdout, cancel}
	}
	if se != nil {
		errOut = &pipeWriter{stderr, cancel}
		// One writer makes exec use one pipe, which keeps the order for 2>&1.
		if so != nil && os.SameFile(so, se) {
			errOut = out
		}
	}
	return ctx, out, errOut, func() {
		signal.Stop(sigpipe)
		cancel(nil)
		stopSignals()
	}
}

// pipeInfo returns nil unless w is a pipe or a socket: ssh gets terminals and
// regular files directly.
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
