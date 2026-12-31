// Package server keeps sx running when its terminal goes away, like dtach:
// the server owns a pty with the sx TUI on it and relays it to one client at
// a time over a unix socket. A client detaches on the prefix d key, when its
// terminal closes, or when another client attaches.
package server

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// Environment of the processes around the server.
const (
	// RoleEnv is "server" in the server process and "tui" in the TUI child;
	// both remove it at once so that shells and ssh do not inherit it.
	RoleEnv = "SX_ROLE"
	// InsideEnv is set for everything that runs under a server, so that sx
	// started in a local shell does not attach to the server it runs in.
	InsideEnv = "SX_INSIDE"
	// ControlFd is the fd of the TUI child's end of the control socket.
	ControlFd = 3
)

// Frame types: a frame is its type, a big-endian uint32 length and the payload.
const (
	fHello    = 'h' // client: rows, cols (uint16 each), then the open request (may be empty)
	fData     = 'd' // both ways: terminal bytes
	fSize     = 's' // client: rows, cols
	fExit     = 'x' // server: the TUI exited with this code (int32); the server is gone
	fDetached = 'D' // server: the client is detached, payload says why
)

// Control lines between the server and the TUI child. With ordered input,
// attached and detach carry the same positive decimal attachment ID.
const (
	CtlDetach        = "detach"
	CtlOpen          = "open "          // followed by the open request (JSON) on the same line
	CtlAttached      = "attached"       // server: a terminal shows the TUI
	CtlInput         = "input "         // hex terminal bytes for the sx child
	CtlAway          = "away"           // server: no terminal shows the TUI
	CtlPasteOverflow = "paste-overflow" // replaces the oversized body and closing marker
	CtlPasteCanceled = "paste-canceled" // replaces the interrupted body and closing marker
)

// CtlLineMax is the longest control line with its newline that the TUI reads.
const CtlLineMax = 1 << 20

// SocketPath is where the server listens.
func SocketPath() string { return filepath.Join(paths.RuntimeDir(), "server.sock") }

type frameConn struct {
	c       net.Conn
	r       *bufio.Reader
	mu      sync.Mutex
	timeout time.Duration // per write; 0: none
}

func newFrameConn(c net.Conn) *frameConn { return &frameConn{c: c, r: bufio.NewReader(c)} }

// clientTimeout is how long the server waits for a client to take output.
// The server writes under its lock, so a client whose terminal hangs would
// otherwise stop the TUI's output and keep any other terminal from attaching.
var clientTimeout = 10 * time.Second

func (f *frameConn) send(t byte, p []byte) error {
	b := make([]byte, 5, 5+len(p))
	b[0] = t
	binary.BigEndian.PutUint32(b[1:], uint32(len(p)))
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.timeout > 0 {
		_ = f.c.SetWriteDeadline(time.Now().Add(f.timeout))
	}
	_, err := f.c.Write(append(b, p...))
	return err
}

func (f *frameConn) recv() (byte, []byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(f.r, h[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(h[1:])
	if n > 1<<20 {
		return 0, nil, errors.New("frame too large")
	}
	p := make([]byte, n)
	_, err := io.ReadFull(f.r, p)
	return h[0], p, err
}

func sizeBytes(rows, cols int) []byte {
	b := make([]byte, 4)
	binary.BigEndian.PutUint16(b, uint16(rows))
	binary.BigEndian.PutUint16(b[2:], uint16(cols))
	return b
}

func parseSize(b []byte) (rows, cols int, ok bool) {
	if len(b) < 4 {
		return 0, 0, false
	}
	return int(binary.BigEndian.Uint16(b)), int(binary.BigEndian.Uint16(b[2:])), true
}

// firstWait is how long a server whose TUI exited before any client came
// waits for one, so that the first client still gets the output and code.
var firstWait = 5 * time.Second

// pendingMax caps the output kept for the first client.
const pendingMax = 1 << 20

type server struct {
	pty     *os.File
	cmd     *exec.Cmd
	ctl     io.ReadWriter
	mu      sync.Mutex
	input   clientInput
	ordered bool
	shown   *frameConn // guarded by input
	cur     *frameConn
	ownerID uint64 // guarded by mu with cur
	pending []byte // output before the first client
	seen    bool   // a client has attached
	first   chan struct{}
}

// Serve listens on sock and runs cmd (the TUI) on a new pty with the control
// socket as fd 3. It returns the TUI's exit code after sending it to the
// client attached then.
func Serve(sock string, cmd *exec.Cmd) (int, error) {
	// Whoever can connect controls every session: the directory is the
	// user's alone, the socket too.
	if err := fsutil.EnsureDir(filepath.Dir(sock)); err != nil {
		return 1, err
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return 1, err
	}
	defer os.Remove(sock)
	defer ln.Close()
	if err := os.Chmod(sock, 0o600); err != nil {
		return 1, err
	}
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		return 1, err
	}
	syscall.CloseOnExec(fds[0])
	syscall.CloseOnExec(fds[1]) // the child gets it as fd 3 through ExtraFiles
	ctl, child := os.NewFile(uintptr(fds[0]), "sx-control"), os.NewFile(uintptr(fds[1]), "sx-control")
	defer ctl.Close()
	cmd.ExtraFiles = []*os.File{child}
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
	child.Close()
	if err != nil {
		return 1, err
	}
	defer ptmx.Close()
	s := &server{pty: ptmx, cmd: cmd, ctl: ctl, first: make(chan struct{}), ordered: slices.Contains(cmd.Env, RoleEnv+"=tui")}
	outDone := make(chan struct{})
	go func() {
		s.relayOutput()
		close(outDone)
	}()
	go s.control()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			f := newFrameConn(c)
			f.timeout = clientTimeout
			go s.serveClient(f)
		}
	}()
	return s.waitAndExit(outDone)
}

func (s *server) waitAndExit(outDone <-chan struct{}) (int, error) {
	code := 0
	if err := s.cmd.Wait(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return 1, err
		}
		code = ee.ExitCode()
	}
	select {
	case <-outDone:
	case <-time.After(500 * time.Millisecond):
	}
	select {
	case <-s.first:
	case <-time.After(firstWait):
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur != nil {
		_ = s.cur.send(fExit, binary.BigEndian.AppendUint32(nil, uint32(int32(code))))
		s.cur.c.Close()
	}
	return code, nil
}

func (s *server) relayOutput() {
	buf := make([]byte, 32*1024)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.forwardOutputLocked(buf[:n])
			s.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (s *server) forwardOutputLocked(p []byte) {
	switch {
	case s.cur != nil:
		if s.cur.send(fData, p) != nil {
			s.cur.c.Close()
			s.setClientLocked(nil)
		}
	case !s.seen && len(s.pending)+len(p) <= pendingMax:
		s.pending = append(s.pending, p...)
	}
}

func (s *server) control() {
	sc := bufio.NewScanner(s.ctl)
	for sc.Scan() {
		s.handleControl(sc.Text())
	}
}

func (s *server) handleControl(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := CtlDetach
	if s.ordered {
		want += " " + strconv.FormatUint(s.ownerID, 10)
	}
	if s.cur == nil || line != want {
		return
	}
	s.dropLocked("detached")
	s.setClientLocked(nil)
}

func (s *server) dropLocked(why string) {
	if s.cur != nil {
		_ = s.cur.send(fDetached, []byte(why))
		s.cur.c.Close()
	}
}

// For the sx child the input writer sends visibility changes in order with
// keystrokes. It must never wait for the TUI while holding the output lock.
func (s *server) setClientLocked(f *frameConn) {
	was := s.cur != nil
	s.cur = f
	if s.ordered {
		if f != nil {
			s.ownerID++
		}
		return
	}
	switch {
	case f != nil:
		_, _ = s.ctl.Write([]byte(CtlAttached + "\n"))
	case f == nil && was:
		_, _ = s.ctl.Write([]byte(CtlAway + "\n"))
	}
}

func (s *server) attachClient(f *frameConn) bool {
	t, p, err := f.recv()
	if err != nil || t != fHello {
		return false
	}
	rows, cols, ok := parseSize(p)
	if !ok {
		return false
	}
	open := p[4:]
	if len(CtlOpen)+len(open)+1 > CtlLineMax {
		return false
	}
	return s.attach(f, rows, cols, open)
}

func (s *server) attach(f *frameConn, rows, cols int, open []byte) bool {
	s.input.Lock()
	defer s.input.Unlock()
	if err := s.resetInput(); err != nil {
		return false
	}
	s.mu.Lock()
	s.dropLocked("attached from another terminal")
	s.setClientLocked(f)
	id := s.ownerID
	if len(s.pending) > 0 {
		_ = f.send(fData, s.pending)
		s.pending = nil
	}
	if !s.seen {
		s.seen = true
		close(s.first)
	}
	s.mu.Unlock()
	s.resize(rows, cols, true)
	if s.ordered {
		s.shown = f
		_, _ = io.WriteString(s.ctl, CtlAttached+" "+strconv.FormatUint(id, 10)+"\n")
	}
	if len(open) > 0 && !strings.Contains(string(open), "\n") {
		_, _ = s.ctl.Write([]byte(CtlOpen + string(open) + "\n"))
	}
	return true
}

func (s *server) serveClient(f *frameConn) {
	defer f.c.Close()
	if !s.attachClient(f) {
		return
	}
	for {
		t, p, err := f.recv()
		if err != nil || !s.forward(f, t, p) {
			break
		}
	}
	s.input.Lock()
	defer s.input.Unlock()
	s.mu.Lock()
	current := s.cur == f || s.cur == nil
	if s.cur == f {
		s.setClientLocked(nil)
	}
	s.mu.Unlock()
	if current {
		_ = s.resetInput()
	}
	if s.shown == f {
		s.shown = nil
		_, _ = io.WriteString(s.ctl, CtlAway+"\n")
	}
}

func (s *server) forward(f *frameConn, t byte, p []byte) bool {
	s.input.Lock()
	defer s.input.Unlock()
	s.mu.Lock()
	current := s.cur == f
	s.mu.Unlock()
	if !current {
		return false
	}
	switch t {
	case fData:
		return s.input.write(s.inputWriter(), p) == nil
	case fSize:
		if r, c, ok := parseSize(p); ok {
			s.resize(r, c, false)
		}
	}
	return true
}

// resize sets the pty size; redraw makes the TUI repaint all of its screen
// for a new client even when the size did not change.
func (s *server) resize(rows, cols int, redraw bool) {
	if rows <= 0 || cols <= 0 {
		return
	}
	// Serve can close the pty during a client resize. Control keeps the
	// descriptor valid through the ioctl.
	rc, err := s.pty.SyscallConn()
	if err != nil {
		return
	}
	if err := rc.Control(func(fd uintptr) {
		_ = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(rows), Col: uint16(cols)})
	}); err != nil {
		return
	}
	if redraw && s.cmd.Process != nil {
		_ = s.cmd.Process.Signal(syscall.SIGWINCH)
	}
}
