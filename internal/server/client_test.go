package server

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

func attachReply(t *testing.T, out io.Writer, kind byte, payload []byte) (Result, error) {
	t.Helper()
	in, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	c, peer := net.Pipe()
	defer peer.Close()
	if err := peer.SetDeadline(time.Now().Add(waitLimit)); err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		res Result
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := Attach(c, in, out, nil)
		done <- outcome{res, err}
	}()

	f := newFrameConn(peer)
	sendAttachData(t, f)
	if kind == 0 {
		if len(payload) != 0 {
			if _, err := peer.Write(payload); err != nil {
				t.Fatal(err)
			}
		}
		peer.Close()
	} else if err := f.send(kind, payload); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		return got.res, got.err
	case <-time.After(waitLimit):
		t.Fatal("Attach did not return")
		return Result{}, nil
	}
}

func sendAttachData(t *testing.T, f *frameConn) {
	t.Helper()
	if k, size, err := f.recv(); err != nil || k != fHello || !bytes.Equal(size, sizeBytes(24, 80)) {
		t.Fatalf("hello: %q %v, %v", k, size, err)
	}
	if err := f.send(fData, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := f.send('?', []byte("ignore")); err != nil {
		t.Fatal(err)
	}
	if err := f.send(fData, []byte("two")); err != nil {
		t.Fatal(err)
	}
}

func TestAttachResults(t *testing.T) {
	for _, tc := range []struct {
		name    string
		kind    byte
		payload []byte
		want    Result
	}{
		{"exit", fExit, []byte{0, 0, 0, 7}, Result{Code: 7}},
		{"signaled", fExit, []byte{255, 255, 255, 255}, Result{Code: -1}},
		{"short exit", fExit, []byte{7}, Result{Code: 1}},
		{"long exit", fExit, []byte{0, 0, 0, 7, 0}, Result{Code: 1}},
		{"detach", fDetached, []byte("done"), Result{Detached: "done"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			got, err := attachReply(t, &out, tc.kind, tc.payload)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want || out.String() != modesOn+"onetwo"+modesOff {
				t.Fatalf("result %+v, output %q", got, out.String())
			}
		})
	}
}

func TestAttachLostServer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fragment []byte
		cause    error
	}{
		{"between frames", nil, io.EOF},
		{"partial data", []byte{fData, 0, 0, 0, 4, 'a', 'b'}, io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			got, err := attachReply(t, &out, 0, tc.fragment)
			if !errors.Is(err, tc.cause) || err.Error() != "lost the sx server: "+tc.cause.Error() {
				t.Fatalf("lost server error: %v", err)
			}
			if got != (Result{Detached: "lost the sx server"}) || out.String() != modesOn+"onetwo"+modesOff {
				t.Fatalf("result %+v, output %q", got, out.String())
			}
		})
	}
}

type failedTerminal struct {
	attempted bytes.Buffer
}

func (w *failedTerminal) Write(p []byte) (int, error) {
	w.attempted.Write(p)
	return 0, io.ErrClosedPipe
}

func TestAttachWriteFailure(t *testing.T) {
	var out failedTerminal
	got, err := attachReply(t, &out, fExit, []byte{0, 0, 0, 7})
	if err != nil || got != (Result{Code: 7}) {
		t.Fatalf("result %+v, error %v", got, err)
	}
	if output := out.attempted.String(); output != modesOn+"onetwo"+modesOff {
		t.Fatalf("attempted output %q", output)
	}
}
