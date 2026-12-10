package server

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) { b.mu.Lock(); defer b.mu.Unlock(); return b.b.Write(p) }
func (b *syncBuf) String() string              { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

// fakeTUI echoes lines; "detach" asks the server to detach, "open" prints
// the open request it got, "answer" answers the request it got, "quit"
// exits 7.
const fakeTUI = `#!/bin/sh
stty -echo
echo READY
while read -r l; do
  case "$l" in
  detach) echo detach >&3 ;;
  open) read -r o <&3; echo "GOT $o" ;;
  answer) read -r q <&3; set -- $q; echo "REQ $3"; echo "reply $2 {\"lines\":[\"ok\"]}" >&3 ;;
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
	c, err := DialWait(sock, 5*time.Second)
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
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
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
	case <-time.After(5 * time.Second):
		t.Fatal("client did not end")
	}
	return Result{}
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
	io.WriteString(b.in, "open\n")
	b.wait(t, `GOT open {"Target":"web1"}`)
	c := attach(t, sock, "")
	if r := b.end(t); !strings.Contains(r.Detached, "another terminal") {
		t.Fatalf("takeover: %+v", r)
	}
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
	c, err := DialWait(sock, 5*time.Second)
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

func TestServerRequest(t *testing.T) {
	old := replyTimeout
	replyTimeout = 300 * time.Millisecond
	t.Cleanup(func() { replyTimeout = old })
	dir := t.TempDir()
	prog := filepath.Join(dir, "tui")
	if err := os.WriteFile(prog, []byte(fakeTUI), 0o755); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "run", "server.sock")
	if _, err := Ask(sock, Request{Op: "panes"}); err != ErrNoServer {
		t.Fatalf("ask without server: %v", err)
	}
	go func() { _, _ = Serve(sock, exec.Command(prog)) }()
	a := attach(t, sock, "")
	a.wait(t, "READY")
	if rep, err := Ask(sock, Request{Op: "panes"}); err != nil || rep.Error != "sx did not answer" {
		t.Fatalf("no answer: %+v %v", rep, err)
	}
	io.WriteString(a.in, "answer\n") // takes the request that was not answered
	got := make(chan Reply, 1)
	go func() {
		rep, err := Ask(sock, Request{Op: "capture", Pane: "1.1"})
		if err != nil {
			t.Error(err)
		}
		got <- rep
	}()
	time.Sleep(100 * time.Millisecond)
	io.WriteString(a.in, "answer\n")
	select {
	case rep := <-got:
		if len(rep.Lines) != 1 || rep.Lines[0] != "ok" {
			t.Fatalf("reply %+v", rep)
		}
		a.wait(t, `REQ {"op":"capture","pane":"1.1"}`)
	case <-time.After(5 * time.Second):
		t.Fatal("no reply")
	}
	io.WriteString(a.in, "quit\n")
	a.end(t)
}
