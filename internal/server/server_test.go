package server

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
)

// waitLimit bounds the waits of these tests; generous, as on a loaded
// machine one GC pause can take seconds.
const waitLimit = 30 * time.Second

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) { b.mu.Lock(); defer b.mu.Unlock(); return b.b.Write(p) }
func (b *syncBuf) String() string              { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

// fakeTUI echoes lines; "detach" asks the server to detach, "ctl" prints
// the control lines it got, "quit" exits 7.
const fakeTUI = `#!/bin/sh
stty -echo
echo READY
while read -r l; do
  case "$l" in
  detach) echo detach >&3 ;;
  ctl) printf 'GOT %s\n' "$(timeout 0.3 cat <&3 | tr '\n' '|')" ;;
  quit) exit 7 ;;
  *) echo "ECHO $l" ;;
  esac
done
`

type client struct {
	in  *os.File
	out *syncBuf
	res chan Result
}

func attach(t *testing.T, sock string, open string) *client {
	t.Helper()
	c, err := DialWait(sock, waitLimit)
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	cl := &client{in: w, out: &syncBuf{}, res: make(chan Result, 1)}
	go func() {
		res, _ := Attach(c, r, cl.out, []byte(open))
		cl.res <- res
	}()
	return cl
}

func (c *client) wait(t *testing.T, s string) {
	t.Helper()
	for end := time.Now().Add(waitLimit); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if strings.Contains(c.out.String(), s) {
			return
		}
	}
	t.Fatalf("no %q in %q", s, c.out.String())
}

func (c *client) end(t *testing.T) Result {
	t.Helper()
	select {
	case r := <-c.res:
		return r
	case <-time.After(waitLimit):
		t.Fatal("client did not end")
	}
	return Result{}
}

func TestDetachOwner(t *testing.T) {
	ctl, err := os.CreateTemp(t.TempDir(), "control")
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	s := &server{ordered: true, ctl: ctl, first: make(chan struct{})}
	var current *observedClient
	for range 2 {
		c, peer := net.Pipe()
		defer c.Close()
		defer peer.Close()
		current = &observedClient{relayClient: relayClient{Conn: c}}
		if !s.attach(newFrameConn(current), 0, 0, nil) {
			t.Fatal("attach failed")
		}
	}
	invalid := []string{"detach 1", "detach", "detach 0", "detach 02", "detach +2", "detach 2 extra", "detach 3"}
	for _, line := range invalid {
		s.handleControl(line)
		if current.closed || current.wrote {
			t.Fatalf("%q affected the new client", line)
		}
	}
	s.handleControl("detach 2")
	if !current.closed || !current.wrote || s.cur != nil {
		t.Fatal("current owner could not detach")
	}
}

func TestServer(t *testing.T) {
	dir := t.TempDir()
	prog := filepath.Join(dir, "tui")
	if err := os.WriteFile(prog, []byte(fakeTUI), 0o755); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "run", "server.sock")
	if _, err := Dial(sock); err != ErrNoServer {
		t.Fatalf("dial without server: %v", err)
	}
	done := make(chan int, 1)
	go func() {
		code, err := Serve(sock, exec.Command(prog))
		if err != nil {
			t.Error(err)
		}
		done <- code
	}()

	a := attach(t, sock, "")
	a.wait(t, "READY") // output before the client is kept for it
	a.wait(t, "\x1b[?1049h")
	a.wait(t, "\x1b[?1004h")
	io.WriteString(a.in, "hello\n")
	a.wait(t, "ECHO hello")
	io.WriteString(a.in, "detach\n")
	if r := a.end(t); r.Detached != "detached" {
		t.Fatalf("detach: %+v", r)
	}
	if !strings.HasSuffix(a.out.String(), modesOff) {
		t.Fatalf("modes not reset: %q", a.out.String())
	}
	if !strings.Contains(a.out.String(), "\x1b[?1004l") {
		t.Fatal("focus reporting not reset on detach")
	}

	b := attach(t, sock, `{"Target":"web1"}`)
	io.WriteString(b.in, "ctl\n")
	b.wait(t, `GOT attached|away|attached|open {"Target":"web1"}|`)
	c := attach(t, sock, "")
	if r := b.end(t); !strings.Contains(r.Detached, "another terminal") {
		t.Fatalf("takeover: %+v", r)
	}
	io.WriteString(c.in, "ctl\n")
	c.wait(t, "GOT attached|\r\n")
	io.WriteString(c.in, "quit\n")
	if r := c.end(t); r.Code != 7 || r.Detached != "" {
		t.Fatalf("exit: %+v", r)
	}
	if !strings.Contains(c.out.String(), "\x1b[?1004l") {
		t.Fatal("focus reporting not reset on exit")
	}
	if code := <-done; code != 7 {
		t.Fatalf("server code %d", code)
	}
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatal("socket left behind")
	}
}

// TestServerStalledClient: a client that stops reading is dropped, so the
// TUI's output goes on and another terminal can attach.
func TestServerStalledClient(t *testing.T) {
	defer func(d time.Duration) { clientTimeout = d }(clientTimeout)
	clientTimeout = 200 * time.Millisecond
	dir := t.TempDir()
	sock := filepath.Join(dir, "server.sock")
	done := make(chan int, 1)
	go func() {
		code, _ := Serve(sock, exec.Command("/bin/sh", "-c", "yes flood & read -r l; kill $!; exit 3"))
		done <- code
	}()
	c, err := DialWait(sock, waitLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := newFrameConn(c).send(fHello, sizeBytes(24, 80)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond) // c never reads: the socket fills up

	b := attach(t, sock, "")
	b.wait(t, "flood")
	io.WriteString(b.in, "q\n")
	if r := b.end(t); r.Code != 3 {
		t.Fatalf("exit: %+v", r)
	}
	<-done
}

// TestServerEarlyExit: a TUI that exits before any client attaches still
// gives its output and exit code to the first client.
func TestServerEarlyExit(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "server.sock")
	done := make(chan int, 1)
	go func() {
		code, _ := Serve(sock, exec.Command("/bin/sh", "-c", "echo bad tenant; exit 64"))
		done <- code
	}()
	time.Sleep(300 * time.Millisecond)
	a := attach(t, sock, "")
	if r := a.end(t); r.Code != 64 || !strings.Contains(a.out.String(), "bad tenant") {
		t.Fatalf("%+v %q", r, a.out.String())
	}
	<-done
}

func TestServerResizeClose(t *testing.T) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	s := &server{pty: ptmx}
	s.resize(36, 120, false)
	if rows, cols, err := pty.Getsize(tty); err != nil || rows != 36 || cols != 120 {
		t.Errorf("size %dx%d, error %v", rows, cols, err)
	}

	done := make(chan struct{})
	go func() {
		s.resize(24, 80, false)
		close(done)
	}()
	ptmx.Close()
	<-done
}

func TestOversizedOpenKeepsControlReader(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	type scanResult struct {
		err    error
		opened bool
	}
	scanDone := make(chan scanResult, 1)
	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64*1024), CtlLineMax)
		opened := false
		for sc.Scan() {
			if sc.Text() == `open {"Filter":"web"}` {
				opened = true
			}
		}
		scanDone <- scanResult{sc.Err(), opened}
	}()
	s := &server{ctl: w, first: make(chan struct{})}
	for _, open := range [][]byte{bytes.Repeat([]byte("x"), (1<<20)-4), []byte(`{"Filter":"web"}`)} {
		client, serverConn := net.Pipe()
		done := make(chan struct{})
		go func() { s.serveClient(newFrameConn(serverConn)); close(done) }()
		if err := newFrameConn(client).send(fHello, append(sizeBytes(0, 0), open...)); err != nil {
			t.Fatal(err)
		}
		client.Close()
		select {
		case <-done:
		case <-time.After(waitLimit):
			t.Fatal("server did not finish")
		}
	}
	w.Close()
	if got := <-scanDone; got.err != nil || !got.opened {
		t.Fatalf("TUI control reader: error %v, normal request received %v", got.err, got.opened)
	}
}
