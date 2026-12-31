package server

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/term"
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
	f := newFrameConn(c)
	defer c.Close()
	fd := int(in.Fd())
	rows, cols := 24, 80
	if term.IsTerminal(fd) {
		st, err := term.MakeRaw(fd)
		if err != nil {
			return Result{}, err
		}
		defer func() { _ = term.Restore(fd, st) }()
		if w, h, err := term.GetSize(fd); err == nil {
			rows, cols = h, w
		}
	}
	if err := f.send(fHello, append(sizeBytes(rows, cols), open...)); err != nil {
		return Result{}, err
	}
	_, _ = io.WriteString(out, modesOn)

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)
	go func() {
		for range winch {
			if w, h, err := term.GetSize(fd); err == nil {
				_ = f.send(fSize, sizeBytes(h, w))
			}
		}
	}()
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := in.Read(buf)
			if n > 0 && f.send(fData, buf[:n]) != nil {
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return f.receiveOutput(out)
}

func (f *frameConn) receiveOutput(out io.Writer) (Result, error) {
	for {
		t, p, err := f.recv()
		if err != nil {
			_, _ = io.WriteString(out, modesOff)
			return Result{Detached: "lost the sx server"}, fmt.Errorf("lost the sx server: %w", err)
		}
		switch t {
		case fData:
			_, _ = out.Write(p)
		case fExit:
			_, _ = io.WriteString(out, modesOff)
			code := 1
			if len(p) == 4 {
				code = int(int32(binary.BigEndian.Uint32(p)))
			}
			return Result{Code: code}, nil
		case fDetached:
			_, _ = io.WriteString(out, modesOff)
			return Result{Detached: string(p)}, nil
		}
	}
}
