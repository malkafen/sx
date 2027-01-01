// Package ttyio checks for an interactive terminal.
package ttyio

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Interactive reports whether stdin and stdout are terminals.
func Interactive() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// PollReads bounds a raw terminal read after Poll. A flush can invalidate
// readiness. O_NONBLOCK would also change the shell's file description.
func PollReads(fd int) error {
	state, err := unix.IoctlGetTermios(fd, getTermios)
	if err != nil {
		return err
	}
	if state.Lflag&unix.ICANON != 0 || Background(fd) {
		return io.EOF
	}
	state.Cc[unix.VMIN], state.Cc[unix.VTIME] = 0, 1
	return unix.IoctlSetTermios(fd, setTermios, state)
}

// ReadReady reads a polled descriptor. os.File maps a zero-byte terminal
// timeout to EOF, which only ends input if the tty has hung up.
func ReadReady(in *os.File, buf []byte) (int, error) {
	n, err := in.Read(buf)
	if err != io.EOF || !term.IsTerminal(int(in.Fd())) {
		return n, err
	}
	fds := []unix.PollFd{{Fd: int32(in.Fd()), Events: unix.POLLIN}}
	for {
		_, pollErr := unix.Poll(fds, 0)
		if pollErr == unix.EINTR {
			continue
		}
		if pollErr != nil || fds[0].Revents&(unix.POLLHUP|unix.POLLERR|unix.POLLNVAL) != 0 {
			return n, err
		}
		return 0, nil
	}
}

// Background reports whether another process group owns the foreground
// of this terminal. Non-controlling descriptors have no job-control owner.
// A TIOCGPGRP snapshot cannot make a subsequent TCSETS atomic with a handoff.
func Background(fd int) bool {
	for {
		group, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
		if err != unix.EINTR {
			return err == nil && int32(group) > 0 && group != unix.Getpgrp()
		}
	}
}

// Foreground discards output to another job's terminal. Check on each write.
func Foreground(w io.Writer) io.Writer {
	if f, ok := w.(*os.File); ok && Background(int(f.Fd())) {
		return io.Discard
	}
	return w
}
