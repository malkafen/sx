package server

import (
	"net"
	"os"
	"testing"
)

func TestClientInputRecords(t *testing.T) {
	ctl, err := os.CreateTemp(t.TempDir(), "control")
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	s := &server{ordered: true, ctl: ctl, first: make(chan struct{})}
	c, peer := net.Pipe()
	defer c.Close()
	defer peer.Close()
	first := newFrameConn(&observedClient{relayClient: relayClient{Conn: c}})
	next := newFrameConn(nil)
	if !s.attach(first, 0, 0, nil) || !s.forward(first, fData, []byte("\x02")) {
		t.Fatal("first input failed")
	}
	if !s.attach(next, 0, 0, nil) || s.forward(first, fData, []byte("d")) {
		t.Fatal("takeover failed")
	}
	if !s.forward(next, fData, []byte("d\nattached\n")) {
		t.Fatal("second input failed")
	}
	data, err := os.ReadFile(ctl.Name())
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "attached 1\ninput 02\nattached 2\ninput 640a61747461636865640a\n" {
		t.Fatal("input crossed an attachment boundary")
	}
}
