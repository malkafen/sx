package server

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/ttyio"
)

// ErrNoServer means nothing listens on the socket.
var ErrNoServer = errors.New("no sx server")

// Terminal modes of the TUI, set again on a new client's terminal before the
// TUI repaints (alternate screen, hidden cursor, mouse, focus, bracketed paste)
// and reset on detach (with the cursor shape a pane may have set).
const (
	modesOn  = "\x1b[?1049h\x1b[?7h\x1b[2J\x1b[H\x1b[?25l\x1b[?1002h\x1b[?1006h\x1b[?1004h\x1b[?2004h"
	modesOff = "\x1b[?2026l\x1b[?7h\x1b[?2004l\x1b[?1004l\x1b[?1006l\x1b[?1002l\x1b[0 q\x1b[?25h\x1b[?1049l"
)

// Dial connects to a running server; ErrNoServer when there is none (a
// stale socket is removed).
func Dial(sock string) (net.Conn, error) {
	c, err := net.Dial("unix", sock)
	if err == nil {
		return c, nil
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		_ = os.Remove(sock)
		return nil, ErrNoServer
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoServer
	}
	return nil, err
}

// DialWait waits up to d for a server that is starting.
func DialWait(sock string, d time.Duration) (net.Conn, error) {
	end := time.Now().Add(d)
	for {
		c, err := net.Dial("unix", sock)
		if err == nil || time.Now().After(end) {
			return c, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Result is how an attached client ended.
type Result struct {
	Code     int    // exit code of the TUI when it exited
	Detached string // why the client was detached; "" when the TUI exited
}

// Attach relays the terminal in/out to the server on c until the TUI exits
// or the client is detached. open (JSON) asks the TUI to open a tenant or
// host. A terminal in is put into raw mode and its size followed.
func Attach(c net.Conn, in *os.File, out io.Writer, open []byte) (Result, error) {
	var senders sync.WaitGroup
	var state *term.State
	var screen clientScreen
	fd := int(in.Fd())
	defer func() {
		// Closing the connection also interrupts a blocked input or size frame.
		c.Close()
		senders.Wait()
		screen.query.restore(in, state)
		if screen.out != nil {
			screen.restore()
		}
	}()
	rows, cols := 24, 80
	if term.IsTerminal(fd) {
		st, err := term.MakeRaw(fd)
		if err != nil {
			return Result{}, err
		}
		state = st
		if err := ttyio.PollReads(fd); err != nil {
			return Result{}, err
		}
		if w, h, err := term.GetSize(fd); err == nil {
			rows, cols = h, w
		}
	}
	stop, cancel, err := os.Pipe()
	if err != nil {
		return Result{}, err
	}
	defer cancel.Close()
	f := newFrameConn(c)
	if err := f.send(fHello, append(sizeBytes(rows, cols), open...)); err != nil {
		stop.Close()
		return Result{}, err
	}
	screen.out = out
	_, _ = io.WriteString(ttyio.Foreground(out), modesOn)
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer close(winch)
	defer signal.Stop(winch)
	senders.Go(func() { f.sendSizes(fd, winch) })
	senders.Go(func() { f.sendInput(in, stop, &screen.query) })
	return f.receiveOutput(&screen)
}

func (f *frameConn) sendSizes(fd int, winch <-chan os.Signal) {
	for range winch {
		if w, h, err := term.GetSize(fd); err == nil {
			_ = f.send(fSize, sizeBytes(h, w))
		}
	}
}

func (f *frameConn) sendInput(in, stop *os.File, query *terminalQueries) {
	defer stop.Close()
	fds := []unix.PollFd{
		{Fd: int32(in.Fd()), Events: unix.POLLIN},
		{Fd: int32(stop.Fd()), Events: unix.POLLIN},
	}
	buf := make([]byte, 4096)
	for {
		_, err := unix.Poll(fds, -1)
		if err == unix.EINTR {
			continue
		}
		if err != nil || fds[1].Revents != 0 {
			return
		}
		if ttyio.Background(int(fds[0].Fd)) {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		n, err := ttyio.ReadReady(in, buf)
		query.observe(buf[:n])
		if n > 0 && f.send(fData, buf[:n]) != nil {
			return
		}
		if err != nil {
			return
		}
	}
}

func (f *frameConn) receiveOutput(screen *clientScreen) (Result, error) {
	for {
		t, p, err := f.recv()
		if err != nil {
			return Result{Detached: "lost the sx server"}, fmt.Errorf("lost the sx server: %w", err)
		}
		switch t {
		case fData:
			screen.frame(p)
		case fExit:
			code := 1
			if len(p) == 4 {
				code = int(int32(binary.BigEndian.Uint32(p)))
			}
			screen.query.completed = code == 0
			return Result{Code: code}, nil
		case fDetached:
			return Result{Detached: string(p)}, nil
		}
	}
}
