package server

import (
	"bytes"
	"io"
	"net"
	"os"
	"testing"
)

func relayBlock(t *testing.T, s *server, data string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	_, err = io.WriteString(w, data)
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	s.pty = r
	s.relayOutput()
}

func TestRelayPendingLimit(t *testing.T) {
	before := bytes.Repeat([]byte("a"), pendingMax-1)
	s := &server{pending: bytes.Clone(before)}
	relayBlock(t, s, "xy")
	if !bytes.Equal(s.pending, before) {
		t.Fatal("overflowing block changed pending output")
	}
	relayBlock(t, s, "z")
	relayBlock(t, s, "x")
	if !bytes.Equal(s.pending, append(before, 'z')) {
		t.Fatal("expected output up to the exact limit")
	}
}

type relayClient struct {
	net.Conn
	closed bool
}

func (c *relayClient) Close() error {
	c.closed = true
	return c.Conn.Close()
}

func TestRelayWriteFailure(t *testing.T) {
	ctl, err := os.CreateTemp(t.TempDir(), "control")
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	c, peer := net.Pipe()
	defer c.Close()
	peer.Close()
	client := &relayClient{Conn: c}
	s := &server{cur: newFrameConn(client), ctl: ctl, seen: true}

	relayBlock(t, s, "lost")
	if !client.closed || s.cur != nil {
		t.Fatal("failed client was not dropped")
	}
	relayBlock(t, s, "after")
	if len(s.pending) != 0 {
		t.Fatal("buffered output after detach")
	}
	if b, err := os.ReadFile(ctl.Name()); err != nil || string(b) != CtlAway+"\n" {
		t.Fatalf("control output %q, error %v", b, err)
	}
}
