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

func TestAdjacentClientEscapes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const esc = bracket.Escape
		for _, key := range []string{"\x1b\x1b", "\x1b" + esc, esc + esc} {
			for split := range len(key) {
				var in clientInput
				var out bytes.Buffer
				writeClientInput(t, &in, &out, key[:split])
				time.Sleep(23 * time.Millisecond)
				writeClientInput(t, &in, &out, key[split:])
				time.Sleep(2 * bracket.JoinWait)
				synctest.Wait()
				checkClientEscapes(t, out.Bytes())
			}
		}
	})
}

func checkClientEscapes(t *testing.T, p []byte) {
	t.Helper()
	events := make(chan uv.Event, len(p)+1)
	reader := uv.NewTerminalReader(bytes.NewReader(p), "xterm")
	if err := reader.StreamEvents(t.Context(), events); err != nil {
		t.Fatal(err)
	}
	close(events)
	if len(events) != 2 {
		t.Fatalf("expected two Escapes, got %d events", len(events))
	}
	for event := range events {
		key, ok := event.(uv.KeyPressEvent)
		if !ok || key.Code != uv.KeyEscape || key.Mod != 0 {
			t.Fatalf("expected independent Escape, got %T", event)
		}
	}
}

func TestClientAdjacentPasteBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var in clientInput
		var out bytes.Buffer
		writeClientInput(t, &in, &out, "\x1b")
		for range 4 {
			time.Sleep(225 * time.Millisecond)
			writeClientInput(t, &in, &out, "\x1b")
			if out.String() != bracket.Escape {
				t.Fatal("previous Escape delayed or replayed")
			}
			out.Reset()
		}
		time.Sleep(200 * time.Millisecond)
		writeClientInput(t, &in, &out, "[200~/def")
		if out.String() != ansi.BracketedPasteStart {
			t.Fatal("paste reached key handling")
		}
		in.Lock()
		err := in.reset(&out)
		in.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		writeClientInput(t, &in, &out, "next")
		time.Sleep(2 * bracket.JoinWait)
		synctest.Wait()
		if out.String() != ansi.BracketedPasteStart+ansi.BracketedPasteEnd+"next" {
			t.Fatal("takeover leaked a key or paste body")
		}
	})
}
