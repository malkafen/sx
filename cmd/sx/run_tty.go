package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"time"

	"github.com/malkafen/sx/internal/runner"
)

// SSH can inherit the terminal directly. sx's diagnostics still need the
// host's output deadline, including after ssh has already exited.
func (h *hostOutput) diagnostics(w io.Writer) io.Writer {
	if _, direct := w.(*os.File); direct {
		return h.stderr
	}
	return w
}

func terminalReport(w io.Writer) io.Writer {
	p, ok := w.(*pipeWriter)
	if !ok || !p.tty {
		return w
	}
	report := *p
	report.finalReport = true
	return &report
}

// Reserve the last part of the shared budget for explaining a cut-off result.
// A host timeout has its own budget. Waiting for the gate counts against it.
func (w *pipeWriter) terminalRemaining() time.Duration {
	const diagnostic = 50 * time.Millisecond
	start := w.drainStart
	limit := 500 * time.Millisecond
	if w.host != nil {
		limit = diagnostic
		if w.host.drainStart != nil && w.host.ctx.Err() == context.DeadlineExceeded {
			start = w.host.drainStart
		}
	} else if !w.finalReport {
		limit -= diagnostic
	}
	return limit - time.Since(start())
}

func (w *pipeWriter) waitTerminalGate() bool {
	left := w.terminalRemaining()
	if left <= 0 {
		return false
	}
	select {
	case w.gate <- struct{}{}:
		return true
	case <-time.After(left):
		return false
	}
}

// A tty can pause or another writer can fill a pipe after POLLOUT. Keep ownership
// of the bytes and the gate until the kernel returns or the process exits.
func (w *pipeWriter) writeGuarded(p []byte) (int, error) {
	type result struct {
		n   int
		err error
	}
	// Results can start after the grace period. poll(0) still checks for
	// space, but the worker needs a chance to return a ready write.
	readyOnly := !w.tty && w.wait.Err() != nil
	done := make(chan result, 1)
	data := bytes.Clone(p)
	go func() {
		n, err := w.writeFile(data, w.guarded && !readyOnly)
		done <- result{n, err}
	}()
	left := 10 * time.Millisecond
	if !readyOnly {
		select {
		case r := <-done:
			return r.n, r.err
		case <-w.wait.Done():
			if !w.tty {
				return 0, runner.ErrOutputInterrupted
			}
		}
		left = w.terminalRemaining()
	}
	select {
	case r := <-done:
		return r.n, r.err
	case <-time.After(left):
		return 0, runner.ErrOutputInterrupted
	}
}

// The prompt owns a nonblocking /dev/tty. os.File.Write would still wait
// for a paused terminal without checking for cancellation.
func writePrompt(ctx context.Context, tty *os.File, text string) error {
	w := pipeWriter{wait: ctx}
	_, err := w.write(int(tty.Fd()), []byte(text), false)
	return err
}
