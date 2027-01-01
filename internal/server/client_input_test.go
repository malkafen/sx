package server

import (
	"bytes"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/ttyio"
)

type shellPrompt struct {
	tty, master *os.File
	initial     *term.State
	restored    bool
}

func (p *shellPrompt) Write(buf []byte) (int, error) {
	if bytes.Contains(buf, []byte(modesOff)) {
		now, err := term.GetState(int(p.tty.Fd()))
		p.restored = err == nil && *now == *p.initial
		_, _ = p.master.WriteString("next\n")
	}
	return len(buf), nil
}

func TestAttachReleasesInput(t *testing.T) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	initial, err := term.GetState(int(tty.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	out := &shellPrompt{tty: tty, master: master, initial: initial}
	c, peer := net.Pipe()
	defer peer.Close()
	done := make(chan error, 1)
	go func() {
		_, err := Attach(c, tty, out, nil)
		done <- err
	}()
	sendQuit(t, peer, master)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(waitLimit):
		t.Fatal("Attach did not return")
	}
	if !out.restored {
		t.Error("returned to the main screen before restoring terminal input")
	}
	if _, err := master.WriteString("last\n"); err != nil {
		t.Fatal(err)
	}
	var buf [64]byte
	if n, err := tty.Read(buf[:]); err != nil || string(buf[:n]) != "next\n" {
		t.Fatalf("shell input: %q, %v", buf[:n], err)
	}
}

func sendQuit(t *testing.T, peer net.Conn, master *os.File) {
	t.Helper()
	if err := peer.SetDeadline(time.Now().Add(waitLimit)); err != nil {
		t.Fatal(err)
	}
	f := newFrameConn(peer)
	if k, _, err := f.recv(); err != nil || k != fHello {
		t.Fatalf("hello: %q, %v", k, err)
	}
	if _, err := master.WriteString("\x11"); err != nil {
		t.Fatal(err)
	}
	if k, buf, err := f.recv(); err != nil || k != fData || string(buf) != "\x11" {
		t.Fatalf("quit key: %q %q, %v", k, buf, err)
	}
	if err := f.send(fExit, []byte{0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
}

func TestAttachStaleReadiness(t *testing.T) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	fd := int(tty.Fd())
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil {
		t.Fatal(err)
	}
	c, peer := net.Pipe()
	defer peer.Close()
	done := make(chan error, 1)
	go func() {
		_, err := Attach(c, tty, io.Discard, nil)
		done <- err
	}()
	// A net.Pipe write blocks until the peer reads hello. The tty is raw
	// already, but the input relay cannot consume the pending byte yet.
	var kind [1]byte
	if _, err := io.ReadFull(peer, kind[:]); err != nil || kind[0] != fHello {
		t.Fatalf("hello: %q, %v", kind, err)
	}
	if got, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err != nil || got != flags {
		t.Fatalf("file status flags: %d, want %d, %v", got, flags, err)
	}
	checkStaleRead(t, master, tty)
	peer.Close()
	select {
	case <-done:
	case <-time.After(waitLimit):
		t.Fatal("Attach did not return")
	}
}

func checkStaleRead(t *testing.T, master, tty *os.File) {
	t.Helper()
	fd := int(tty.Fd())
	var buf [1]byte
	if _, err := master.WriteString("a"); err != nil {
		t.Fatal(err)
	}
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	if n, err := unix.Poll(fds, 1000); err != nil || n != 1 {
		t.Fatalf("poll: %d, %v", n, err)
	}
	if n, err := unix.Read(fd, buf[:]); err != nil || n != 1 || buf[0] != 'a' {
		t.Fatalf("first read: %d, %v", n, err)
	}
	consumeStaleRead(t, master, tty)
}

func consumeStaleRead(t *testing.T, master, tty *os.File) {
	t.Helper()
	var buf [1]byte
	type result struct {
		n   int
		err error
	}
	read := make(chan result, 1)
	go func() {
		n, err := ttyio.ReadReady(tty, buf[:])
		read <- result{n, err}
	}()
	select {
	case got := <-read:
		if got.n != 0 || got.err != nil {
			t.Errorf("stale poll read: %d, %v", got.n, got.err)
		}
	case <-time.After(time.Second):
		t.Error("read blocked after readiness went stale")
		master.WriteString("b")
		<-read
	}
}

func TestLegacyServerScreenReset(t *testing.T) {
	const query = ansi.RequestPrimaryDeviceAttributes
	const off = ansi.ResetModeAltScreenSaveCursor
	const message = "sx: layout not saved: test\r\n"
	controls := ansi.ShowCursor + query + ansi.SetModeAutoWrap + ansi.SetCursorStyle(0)
	wire := "last frame" + off + controls + message
	for cut := 0; cut <= len(wire); cut++ {
		var out bytes.Buffer
		s := clientScreen{out: &out}
		s.frame([]byte(wire[:cut]))
		s.frame([]byte(wire[cut:]))
		want := "last frame" + controls
		if out.String() != want {
			t.Fatalf("before release, split %d: %q, want %q", cut, out.String(), want)
		}
		s.restore()
		if out.String() != want+modesOff+message {
			t.Fatalf("after release, split %d: %q", cut, out.String())
		}
	}
}
