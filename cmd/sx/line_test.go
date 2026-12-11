package main

import (
	"bytes"
	"strings"
	"sync"
	"testing"
)

func TestGroupLongLine(t *testing.T) {
	var out bytes.Buffer
	w := &lineWriter{mu: &sync.Mutex{}, w: &out, pfx: "host | "}
	chunk := []byte(strings.Repeat("x", 8192))
	for range 128 {
		if _, err := w.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.buf) > 65536 {
		t.Fatalf("buffer grew to %d bytes", len(w.buf))
	}
	if _, err := w.Write([]byte("\r\nnext\n")); err != nil {
		t.Fatal(err)
	}
	w.flush()
	want := "host | " + strings.Repeat("x", 8192*128) + "\nhost | next\n"
	if out.String() != want {
		t.Fatal("long line output differs")
	}
}
