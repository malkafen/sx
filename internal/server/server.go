// Package server keeps sx running when its terminal goes away, like dtach:
// the server owns a pty with the sx TUI on it and relays it to one client at
// a time over a unix socket. A client detaches on the prefix d key, when its
// terminal closes, or when another client attaches.
package server

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"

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
	fRequest  = 'r' // client, instead of fHello: a Request (JSON); no terminal is attached
	fReply    = 'R' // server: the Reply (JSON) to the request; then the connection closes
)

// Control lines between the server and the TUI child.
const (
	CtlDetach = "detach"
	CtlOpen   = "open "  // followed by the open request (JSON) on the same line
	CtlReq    = "req "   // server to TUI: an id, a space, a Request (JSON)
	CtlReply  = "reply " // TUI to server: the id, a space, the Reply (JSON)
)

// replyTimeout is how long the server waits for the TUI to answer a request.
var replyTimeout = 10 * time.Second

// ctlMax is the longest control line, a reply with a pane's text.
const ctlMax = 8 << 20

// SocketPath is where the server listens.
func SocketPath() string { return filepath.Join(paths.RuntimeDir(), "server.sock") }

type frameConn struct {
	c       net.Conn
	r       *bufio.Reader
	mu      sync.Mutex
	timeout time.Duration // per write; 0: none
	limit   uint32        // longest frame taken; 0: 1 MiB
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
	if limit := cmp.Or(f.limit, 1<<20); n > limit {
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
	ctl     *os.File
	mu      sync.Mutex
	cur     *frameConn
	pending []byte // output before the first client
	seen    bool   // a client has attached
	first   chan struct{}
	ctlMu   sync.Mutex // whole lines to ctl
	reqs    map[uint64]chan []byte
	reqID   uint64
}

func (s *server) ctlLine(line string) {
	s.ctlMu.Lock()
	defer s.ctlMu.Unlock()
	_, _ = s.ctl.Write([]byte(line + "\n"))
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
	s := &server{pty: ptmx, cmd: cmd, ctl: ctl, first: make(chan struct{}), reqs: make(map[uint64]chan []byte)}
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
	code := 0
	if err := cmd.Wait(); err != nil {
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
			switch {
			case s.cur != nil:
				if s.cur.send(fData, buf[:n]) != nil {
					s.cur.c.Close()
					s.cur = nil
				}
			case !s.seen && len(s.pending)+n <= pendingMax:
				s.pending = append(s.pending, buf[:n]...)
			}
			s.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (s *server) control() {
	sc := bufio.NewScanner(s.ctl)
	sc.Buffer(make([]byte, 64*1024), ctlMax)
	for sc.Scan() {
		line := sc.Text()
		if line == CtlDetach {
			s.mu.Lock()
			s.detachLocked("detached")
			s.mu.Unlock()
			continue
		}
		if rest, ok := strings.CutPrefix(line, CtlReply); ok {
			id, js, _ := strings.Cut(rest, " ")
			n, err := strconv.ParseUint(id, 10, 64)
			if err != nil {
				continue
			}
			s.mu.Lock()
			ch := s.reqs[n]
			delete(s.reqs, n)
			s.mu.Unlock()
			if ch != nil {
				ch <- []byte(js)
			}
		}
	}
}

// request passes a client's request to the TUI and its reply back.
func (s *server) request(f *frameConn, req []byte) {
	if !json.Valid(req) {
		return
	}
	var compact bytes.Buffer
	if json.Compact(&compact, req) != nil {
		return
	}
	ch := make(chan []byte, 1)
	s.mu.Lock()
	s.reqID++
	id := s.reqID
	s.reqs[id] = ch
	s.mu.Unlock()
	s.ctlLine(fmt.Sprintf("%s%d %s", CtlReq, id, compact.String()))
	var rep []byte
	select {
	case rep = <-ch:
	case <-time.After(replyTimeout):
		s.mu.Lock()
		delete(s.reqs, id)
		s.mu.Unlock()
		rep, _ = json.Marshal(Reply{Error: "sx did not answer"})
	}
	_ = f.send(fReply, rep)
}

func (s *server) detachLocked(why string) {
	if s.cur != nil {
		_ = s.cur.send(fDetached, []byte(why))
		s.cur.c.Close()
		s.cur = nil
	}
}

func (s *server) serveClient(f *frameConn) {
	defer f.c.Close()
	t, p, err := f.recv()
	if err == nil && t == fRequest {
		s.request(f, p)
		return
	}
	if err != nil || t != fHello {
		return
	}
	rows, cols, ok := parseSize(p)
	if !ok {
		return
	}
	s.mu.Lock()
	s.detachLocked("attached from another terminal")
	s.cur = f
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
	if open := p[4:]; len(open) > 0 && !strings.Contains(string(open), "\n") {
		s.ctlLine(CtlOpen + string(open))
	}
	for {
		t, p, err := f.recv()
		if err != nil {
			break
		}
		s.mu.Lock()
		current := s.cur == f
		s.mu.Unlock()
		if !current {
			return
		}
		switch t {
		case fData:
			_, _ = s.pty.Write(p)
		case fSize:
			if r, c, ok := parseSize(p); ok {
				s.resize(r, c, false)
			}
		}
	}
	s.mu.Lock()
	if s.cur == f {
		s.cur = nil
	}
	s.mu.Unlock()
}

// resize sets the pty size; redraw makes the TUI repaint all of its screen
// for a new client even when the size did not change.
func (s *server) resize(rows, cols int, redraw bool) {
	if rows <= 0 || cols <= 0 {
		return
	}
	_ = pty.Setsize(s.pty, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
	if redraw && s.cmd.Process != nil {
		_ = s.cmd.Process.Signal(syscall.SIGWINCH)
	}
}
