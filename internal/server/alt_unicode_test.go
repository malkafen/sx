package server

import (
	"bytes"
	"testing"
	"testing/synctest"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
)

func TestClientAltUnicode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, code := range "Л界🙂" {
			for _, gap := range []time.Duration{0, 5, 19, 20, 23} {
				for cut := 1; cut <= len(string(code)); cut++ {
					checkClientUnicode(t, code, cut, gap*time.Millisecond)
				}
			}
		}
	})
}

func checkClientUnicode(t *testing.T, code rune, cut int, gap time.Duration) {
	t.Helper()
	var in clientInput
	var out bytes.Buffer
	text := string(code)
	if gap == 0 {
		writeClientInput(t, &in, &out, "\x1b"+text[:cut])
	} else {
		writeClientInput(t, &in, &out, "\x1b")
		time.Sleep(gap)
		writeClientInput(t, &in, &out, text[:cut])
	}
	alt := gap < 20*time.Millisecond
	if cut < len(text) {
		if alt && out.Len() != 0 {
			t.Fatalf("%U split at %d with %v gap: forwarded partial key", code, cut, gap)
		}
		time.Sleep(23 * time.Millisecond)
		writeClientInput(t, &in, &out, text[cut:])
	}
	checkUnicodeEvents(t, &out, code, alt)
}

func checkUnicodeEvents(t *testing.T, out *bytes.Buffer, code rune, alt bool) {
	t.Helper()
	events := make(chan uv.Event, out.Len()+1)
	if err := uv.NewTerminalReader(out, "xterm").StreamEvents(t.Context(), events); err != nil {
		t.Fatal(err)
	}
	close(events)
	want := uv.KeyPressEvent{Code: code, Mod: uv.ModAlt}
	if !alt {
		if <-events != (uv.KeyPressEvent{Code: uv.KeyEscape}) {
			t.Fatalf("%U: missing standalone Escape", code)
		}
		want = uv.KeyPressEvent{Code: code, Text: string(code)}
	}
	if <-events != want || len(events) != 0 {
		t.Fatalf("%U: wrong key or modifier, expected Alt=%t", code, alt)
	}
}
