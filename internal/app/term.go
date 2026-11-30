package app

import (
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/muesli/cancelreader"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/runner"
)

// rawTerminal puts in into raw mode if it is a terminal; ssh on the inner
// pty does its own line handling.
func rawTerminal(in io.Reader) (restore func()) {
	f, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return func() {}
	}
	st, err := term.MakeRaw(int(f.Fd()))
	if err != nil {
		return func() {}
	}
	return func() { _ = term.Restore(int(f.Fd()), st) }
}

// followSize copies the size of the terminal out to the pty now and on SIGWINCH.
func followSize(out io.Writer, p *runner.Proc) (stop func()) {
	f, ok := out.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return func() {}
	}
	resize := func() {
		if w, h, err := term.GetSize(int(f.Fd())); err == nil {
			p.Resize(h, w)
		}
	}
	resize()
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGWINCH)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-ch:
				resize()
			case <-done:
				return
			}
		}
	}()
	return func() { signal.Stop(ch); close(done) }
}

// copyInput forwards the user's input to ssh until stop is called; stop
// waits for the reader so that no keystroke is taken from the TUI.
func copyInput(dst io.Writer, src io.Reader) (stop func()) {
	cr, err := cancelreader.NewReader(src)
	if err != nil {
		return func() {}
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(dst, cr)
	}()
	return func() {
		if cr.Cancel() {
			wg.Wait()
		}
		cr.Close()
	}
}
