package tui

import (
	"os"
	"testing"
	"testing/synctest"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
)

func TestTerminalAltUnicode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, code := range "Л界🙂" {
			for cut := 1; cut <= len(string(code)); cut++ {
				for _, gap := range []time.Duration{5, 19, 20, 23} {
					checkTerminalUnicode(t, code, cut, gap*time.Millisecond)
				}
			}
		}
	})
}

func checkTerminalUnicode(t *testing.T, code rune, cut int, gap time.Duration) {
	t.Helper()
	r := unicodeReader(t, "\x1b"+string(code), cut, gap)
	events := make(chan uv.Event, 8)
	if err := uv.NewTerminalReader(r, "xterm").StreamEvents(t.Context(), events); err != nil {
		t.Fatal(err)
	}
	close(events)
	want := uv.KeyPressEvent{Code: code, Mod: uv.ModAlt}
	if cut == 1 && gap >= 20*time.Millisecond {
		if <-events != (uv.KeyPressEvent{Code: uv.KeyEscape}) {
			t.Fatalf("%U: missing standalone Escape", code)
		}
		want = uv.KeyPressEvent{Code: code, Text: string(code)}
	}
	if <-events != want || len(events) != 0 {
		t.Fatalf("%U split at %d with %v gap: wrong key or modifier", code, cut, gap)
	}
}

func unicodeReader(t *testing.T, key string, cut int, gap time.Duration) *pasteReader {
	t.Helper()
	r, early := splitKeyReader(t, key, cut, gap)
	if len(early) != 0 {
		t.Fatalf("split at %d released %d bytes early", cut, len(early))
	}
	return r
}

func splitKeyReader(t *testing.T, key string, cut int, gap time.Duration) (*pasteReader, []byte) {
	t.Helper()
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rd.Close() })
	defer wr.Close()
	r := &pasteReader{File: rd}
	var buf [4096]byte
	var n int
	if cut > 0 {
		writeInput(t, wr, key[:cut])
		n, err = r.batch(buf[:], false)
		if err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(gap)
	writeInput(t, wr, key[cut:])
	if err := wr.Close(); err != nil {
		t.Fatal(err)
	}
	return r, buf[:n]
}
