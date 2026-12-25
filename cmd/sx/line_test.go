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

func TestGroupCarriageReturn(t *testing.T) {
	long := strings.Repeat("x", 65535)
	for _, tc := range []struct {
		name   string
		limit  int64
		writes []string
		want   string
	}{
		{"cut", 4, []string{"123\rX"}, "host | 123\r\n"},
		{"unfinished", 0, []string{"10%\r", "20%\r"}, "host | 10%\r20%\r\n"},
		{"crlf", 0, []string{"a\r", "\nb\r\r\n"}, "host | a\nhost | b\r\n"},
		{"chunk crlf", 0, []string{long + "\r", "\n"}, "host | " + long + "\n"},
		{"chunk progress", 0, []string{long + "\r", "x"}, "host | " + long + "\r\nhost | x\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			w := &lineWriter{mu: &sync.Mutex{}, w: &out, pfx: "host | "}
			stream, _, done := capped(tc.limit, w, nil)
			for _, s := range tc.writes {
				if _, err := stream.Write([]byte(s)); err != nil {
					t.Fatal(err)
				}
			}
			done()
			w.flush()
			if out.String() != tc.want {
				t.Fatalf("got suffix %q, want %q", out.String()[max(0, out.Len()-24):], tc.want[max(0, len(tc.want)-24):])
			}
		})
	}
}
