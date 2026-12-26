package main

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
)

func TestSizeText(t *testing.T) {
	for _, tc := range []struct {
		n    int64
		want string
	}{
		{0, "0 bytes"}, {1023, "1023 bytes"}, {1024, "1 KiB"},
		{1025, "1025 bytes"}, {1 << 20, "1 MiB"}, {3 << 20, "3 MiB"},
		{1<<20 + 1024, "1025 KiB"}, {1<<20 + 1, "1048577 bytes"},
	} {
		if got := sizeText(tc.n); got != tc.want {
			t.Errorf("%d: %q, want %q", tc.n, got, tc.want)
		}
	}
}

func TestLineBoundaries(t *testing.T) {
	const size = 64 << 10
	full := strings.Repeat("x", size)
	for _, tc := range []struct {
		name   string
		writes []string
		want   string
	}{
		{"empty after full", []string{full, "\r", "\n\r", "\ntail"}, full + "\n> \n> tail\n"},
		{"full rune", []string{full[:size-4] + "\xf0\x9f", "\x98\x80", "\r", "\n"}, full[:size-4] + "😀\n"},
		{"split rune", []string{full[:size-3] + "\xf0", "\x9f\x98", "\x80\r", "\nnext"}, full[:size-3] + "\n> 😀\n> next\n"},
		{"final CR", []string{full[:size-1], "\r"}, full[:size-1] + "\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			w := &lineWriter{mu: new(sync.Mutex), w: &out, pfx: "> "}
			for _, p := range tc.writes {
				if n, err := w.Write([]byte(p)); n != len(p) || err != nil {
					t.Fatalf("wrote %d of %d: %v", n, len(p), err)
				}
			}
			w.flush()
			if got, want := out.String(), "> "+tc.want; got != want {
				t.Fatalf("length %d, suffix %q, want length %d, suffix %q", len(got), got[max(0, len(got)-24):], len(want), want[max(0, len(want)-24):])
			}
		})
	}
}

func TestLineWritersSharedOutput(t *testing.T) {
	const writers, lines = 8, 100
	var out bytes.Buffer
	var mu sync.Mutex
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range writers {
		wg.Go(func() {
			w := &lineWriter{mu: &mu, w: &out, pfx: fmt.Sprintf("web%d | ", i)}
			<-start
			for j := range lines {
				fmt.Fprint(w, j)
				if j+1 < lines {
					fmt.Fprint(w, "\r")
					fmt.Fprint(w, "\n")
				}
			}
			w.flush()
			if w.err != nil {
				t.Error(w.err)
			}
		})
	}
	close(start)
	wg.Wait()
	counts := make(map[string]int)
	for line := range strings.Lines(out.String()) {
		host, text, ok := strings.Cut(line, " | ")
		if !ok || text != fmt.Sprintf("%d\n", counts[host]) {
			t.Fatalf("unexpected line %q after %d lines for %q", line, counts[host], host)
		}
		counts[host]++
	}
	if len(counts) != writers {
		t.Fatalf("unexpected hosts: %v", counts)
	}
	for i := range writers {
		if n := counts[fmt.Sprintf("web%d", i)]; n != lines {
			t.Errorf("web%d: got %d lines, want %d", i, n, lines)
		}
	}
}

type lineErrors struct {
	log bytes.Buffer
}

func (w *lineErrors) Write(p []byte) (int, error) {
	w.log.Write(p)
	switch string(p) {
	case "first\n":
		return 0, io.ErrClosedPipe
	case "last\n":
		return 0, io.ErrShortWrite
	}
	return len(p), nil
}

func TestLineFirstError(t *testing.T) {
	dst := new(lineErrors)
	w := &lineWriter{mu: new(sync.Mutex), w: dst}
	for _, part := range []string{"first\n", "middle\nlast"} {
		if n, err := w.Write([]byte(part)); err != nil || n != len(part) {
			t.Fatalf("write %q: %d, %v", part, n, err)
		}
	}
	w.flush()
	if w.err != io.ErrClosedPipe || dst.log.String() != "first\nmiddle\nlast\n" {
		t.Fatalf("writes %q, error %v", dst.log.String(), w.err)
	}
}

func TestCapRuneBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name                string
		limit               int64
		last, before, after string
		cut                 bool
	}{
		{"complete", 5, "\x80", "a😀", "a😀", false},
		{"cut", 4, "\x80more", "a", "a", true},
		{"invalid", 3, "x", "a\xf0\x9f", "a\xf0\x9f", true},
		{"incomplete at limit", 4, "", "a", "a\xf0\x9f\x98", false},
		{"incomplete past limit", 2, "", "a", "a\xf0", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			w := &capWriter{w: &out, left: tc.limit}
			for _, part := range []string{"a\xf0", "\x9f", "\x98", tc.last} {
				if n, err := w.Write([]byte(part)); n != len(part) || err != nil {
					t.Fatalf("write %q: %d, %v", part, n, err)
				}
			}
			if out.String() != tc.before {
				t.Errorf("before close %q, want %q", out.String(), tc.before)
			}
			w.close()
			if out.String() != tc.after || w.cut != tc.cut {
				t.Errorf("after close %q, cut %t, want %q, cut %t", out.String(), w.cut, tc.after, tc.cut)
			}
		})
	}
}
