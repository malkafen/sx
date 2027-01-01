package main

import (
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/malkafen/sx/internal/server"
	"github.com/malkafen/sx/internal/ttyio"
)

func relayClient(c net.Conn, open []byte) (server.Result, error) {
	fd := int(os.Stdin.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return server.Attach(c, os.Stdin, os.Stdout, open)
	}
	// A reset on closed stdout must not replace the original signal with SIGPIPE.
	pipe := make(chan os.Signal, 1)
	signal.Notify(pipe, syscall.SIGPIPE)
	defer signal.Stop(pipe)
	signals := make(chan os.Signal, 1)
	for _, s := range []syscall.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM} {
		if !signal.Ignored(s) {
			signal.Notify(signals, s)
		}
	}
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if sig := <-signals; sig != nil {
			c.Close()
			awaitClient(done, fd, state)
			terminateClient(sig.(syscall.Signal))
		}
	}()
	defer func() {
		close(done)
		signal.Stop(signals)
		close(signals)
		<-stopped
	}()
	return server.Attach(c, os.Stdin, os.Stdout, open)
}

func awaitClient(done <-chan struct{}, fd int, state *term.State) {
	select {
	case <-done:
	case <-time.After(time.Second):
		// A full terminal output queue can block Attach even after the socket closes.
		if !ttyio.Background(fd) {
			_ = term.Restore(fd, state)
		}
	}
}

func terminateClient(sig syscall.Signal) {
	signal.Reset(sig)
	if syscall.Kill(os.Getpid(), sig) == nil {
		// Delivery can be asynchronous. Keep the exit status if the signal is ignored.
		time.Sleep(time.Second)
	}
	os.Exit(128 + int(sig))
}
