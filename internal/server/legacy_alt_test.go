package server

import (
	"bytes"
	"testing"
	"testing/synctest"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/bracket"
)

func TestClientLegacyAltKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			seq  string
			code rune
		}{
			{"[A", uv.KeyUp}, {"OA", uv.KeyUp}, {"[D", uv.KeyLeft},
			{"[3~", uv.KeyDelete}, {"[15~", uv.KeyF5}, {"OP", uv.KeyF1},
			{"[2~", uv.KeyInsert}, {"[6~", uv.KeyPgDown}, {"OF", uv.KeyEnd},
		} {
			raw := "\x1b\x1b" + tc.seq
			for cut := range len(raw) {
				var in clientInput
				var out bytes.Buffer
				writeClientInput(t, &in, &out, raw[:cut])
				time.Sleep(5 * time.Millisecond)
				writeClientInput(t, &in, &out, raw[cut:])
				events := make(chan uv.Event, 16)
				if err := uv.NewTerminalReader(&out, "xterm").StreamEvents(t.Context(), events); err != nil {
					t.Fatal(err)
				}
				close(events)
				if <-events != (uv.KeyPressEvent{Code: tc.code, Mod: uv.ModAlt}) || len(events) != 0 {
					t.Fatalf("%s split at %d lost Alt or emitted extra events", tc.seq, cut)
				}
			}
		}
	})
}

func TestClientLegacyAltPaste(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const key = "\x1b\x1b[A"
		const paste = ansi.BracketedPasteStart + key + ansi.BracketedPasteEnd
		var in clientInput
		var out bytes.Buffer
		for _, b := range []byte("\x1b" + paste + key) {
			writeClientInput(t, &in, &out, string(b))
			time.Sleep(5 * time.Millisecond)
		}
		if out.String() != bracket.Escape+paste+key || !in.pending.Deadline().IsZero() {
			t.Fatal("changed Escape, literal paste or subsequent modified arrow")
		}
	})
}
