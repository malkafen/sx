package server

import (
	"bytes"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func clientGreeting(t *testing.T, s *server, send func(net.Conn)) string {
	t.Helper()
	ctl, err := os.CreateTemp(t.TempDir(), "control")
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	s.ctl = ctl
	c, peer := net.Pipe()
	defer peer.Close()
	if err := peer.SetDeadline(time.Now().Add(waitLimit)); err != nil {
		t.Fatal(err)
	}
	conn := &relayClient{Conn: c}
	done := make(chan struct{})
	go func() {
		s.serveClient(newFrameConn(conn))
		close(done)
	}()
	send(peer)
	peer.Close()
	select {
	case <-done:
	case <-time.After(waitLimit):
		t.Fatal("server did not finish")
	}
	if !conn.closed {
		t.Fatal("connection left open")
	}
	b, err := os.ReadFile(ctl.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func rejectedGreeting(t *testing.T, s *server, kind byte, data []byte) string {
	t.Helper()
	return clientGreeting(t, s, func(peer net.Conn) {
		t.Helper()
		if kind == 0 {
			if len(data) > 0 {
				if _, err := peer.Write(data); err != nil {
					t.Fatal(err)
				}
			}
			return
		}
		if err := newFrameConn(peer).send(kind, data); err != nil {
			t.Fatal(err)
		}
		var b [1]byte
		if n, err := peer.Read(b[:]); n != 0 || err != io.EOF {
			t.Fatalf("expected server to close the connection, got %d bytes and %v", n, err)
		}
	})
}

type observedClient struct {
	relayClient
	wrote bool
}

func (c *observedClient) Write(p []byte) (int, error) {
	c.wrote = true
	return len(p), nil
}

func TestInvalidHello(t *testing.T) {
	over := append(sizeBytes(0, 0), bytes.Repeat([]byte("x"), CtlLineMax-len(CtlOpen))...)
	newline := bytes.Clone(over)
	newline[len(newline)-1] = '\n'

	for _, tc := range []struct {
		name string
		kind byte
		data []byte
	}{
		{"closed", 0, nil},
		{"partial body", 0, []byte{fHello, 0, 0, 0, 5, 0, 24, 0, 80}},
		{"wrong type", fSize, sizeBytes(24, 80)},
		{"short size", fHello, []byte{0, 24, 0}},
		{"over limit", fHello, over},
		{"over limit with newline", fHello, newline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkInvalidFirstHello(t, tc.kind, tc.data)
			c, peer := net.Pipe()
			defer c.Close()
			defer peer.Close()
			active := &observedClient{relayClient: relayClient{Conn: c}}
			current := newFrameConn(active)
			s := &server{cur: current, seen: true, first: make(chan struct{})}
			close(s.first)
			control := rejectedGreeting(t, s, tc.kind, tc.data)
			if active.closed || active.wrote {
				t.Fatalf("closed %v, wrote %v", active.closed, active.wrote)
			}
			if !s.seen || s.cur != current || control != "" {
				t.Fatalf("seen %v, replaced %v, control %q", s.seen, s.cur != current, control)
			}
		})
	}
}

func checkInvalidFirstHello(t *testing.T, kind byte, data []byte) {
	t.Helper()
	s := &server{first: make(chan struct{}), pending: []byte("ready")}
	control := rejectedGreeting(t, s, kind, data)
	if s.seen || s.cur != nil || string(s.pending) != "ready" || control != "" {
		t.Fatalf("seen %v, attached %v, pending %q, control %q", s.seen, s.cur != nil, s.pending, control)
	}
	select {
	case <-s.first:
		t.Fatal("reported an invalid first client")
	default:
	}
}

func TestHelloOpenLine(t *testing.T) {
	limit := strings.Repeat("x", CtlLineMax-len(CtlOpen)-1)
	for _, tc := range []struct {
		name string
		open string
		want string
	}{
		{"at limit", limit, CtlOpen + limit + "\n"},
		{"newline", "line\ndetach", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &server{first: make(chan struct{})}
			got := clientGreeting(t, s, func(peer net.Conn) {
				if err := newFrameConn(peer).send(fHello, append(sizeBytes(0, 0), tc.open...)); err != nil {
					t.Fatal(err)
				}
			})
			if got != CtlAttached+"\n"+tc.want+CtlAway+"\n" {
				t.Fatalf("unexpected control output (%d bytes)", len(got))
			}
			if !s.seen || s.cur != nil {
				t.Fatalf("seen %v, still attached %v", s.seen, s.cur != nil)
			}
			select {
			case <-s.first:
			default:
				t.Fatal("first client was not reported")
			}
		})
	}
}
