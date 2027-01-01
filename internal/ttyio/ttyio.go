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
	if state.Lflag&unix.ICANON != 0 {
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
