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
	line := strings.Repeat("x", 1024*1024)
	if _, err := w.Write([]byte(line + "\r\nnext\n")); err != nil {
		t.Fatal(err)
	}
	w.flush()
	want := strings.Repeat("host | "+strings.Repeat("x", 65536)+"\n", 16) + "host | next\n"
	if out.String() != want || cap(w.buf) > 65536 {
		t.Fatalf("long line output or buffer differs (capacity %d)", cap(w.buf))
	}
}

func TestGroupLongLineUTF8AndCarriageReturn(t *testing.T) {
	var out bytes.Buffer
	w := &lineWriter{mu: &sync.Mutex{}, w: &out, pfx: "host | "}
	line := strings.Repeat("x", 65535) + "é\r\n"
	for _, b := range []byte(line) {
		if _, err := w.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	w.flush()
	want := "host | " + strings.Repeat("x", 65535) + "\nhost | é\n"
	if out.String() != want {
		t.Fatal("split UTF-8 line differs")
	}
}
