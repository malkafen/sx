package server

import (
	"bytes"
	"encoding/hex"
	"net"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestOrderedPasteDisconnect(t *testing.T) {
	const start, end = ansi.BracketedPasteStart, ansi.BracketedPasteEnd
	const opening = "a" + start
	for _, tc := range []struct {
		name, rest, want string
	}{
		{"interrupted", "discard" + end[:3], "paste-canceled\n"},
		{"opening only", "", "paste-canceled\n"},
		{"empty", end, CtlInput + hex.EncodeToString([]byte(end)) + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &server{ordered: true, first: make(chan struct{})}
			got := clientGreeting(t, s, func(peer net.Conn) {
				f := newFrameConn(peer)
				if err := f.send(fHello, sizeBytes(0, 0)); err != nil {
					t.Fatal(err)
				}
				for _, part := range []string{opening, tc.rest} {
					if err := f.send(fData, []byte(part)); err != nil {
						t.Fatal(err)
					}
				}
			})
			want := "attached 1\n" + CtlInput + hex.EncodeToString([]byte(opening)) + "\n" + tc.want + "away\n"
			if got != want {
				t.Fatal("paste outcome missing or out of order before disconnect")
			}
		})
	}
}

func TestOrderedPasteTakeover(t *testing.T) {
	var ctl bytes.Buffer
	s := &server{ordered: true, ctl: &ctl, first: make(chan struct{})}
	c, peer := net.Pipe()
	defer c.Close()
	defer peer.Close()
	old := newFrameConn(&observedClient{relayClient: relayClient{Conn: c}})
	next := newFrameConn(nil)
	if !s.attach(old, 0, 0, nil) || !s.forward(old, fData, []byte("a"+ansi.BracketedPasteStart)) {
		t.Fatal("failed to start paste")
	}
	if !s.attach(next, 0, 0, nil) || !s.forward(next, fData, []byte("\r")) {
		t.Fatal("failed to take over")
	}
	want := "attached 1\n" + CtlInput + hex.EncodeToString([]byte("a"+ansi.BracketedPasteStart)) +
		"\npaste-canceled\nattached 2\ninput 0d\n"
	if ctl.String() != want {
		t.Fatal("paste cancellation did not precede the new client's input")
	}
}
