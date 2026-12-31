package server

import (
	"bytes"
	"encoding/hex"
	"testing"
	"testing/synctest"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/bracket"
)

func TestOrderedAltBracketBeforeSplitPaste(t *testing.T) {
	const alt, start, body = "\x1b[", "\x9b200~", "A\x9b201~"
	record := func(data string) string {
		return CtlInput + hex.EncodeToString([]byte(data)) + "\n"
	}
	synctest.Test(t, func(t *testing.T) {
		for cut := 1; cut < len(start); cut++ {
			var out bytes.Buffer
			client := newFrameConn(nil)
			s := &server{ordered: true, ctl: &out, cur: client}
			for _, part := range []string{alt, start[:cut], start[cut:] + body} {
				if !s.forward(client, fData, []byte(part)) {
					t.Fatal("forward failed")
				}
				time.Sleep(5 * time.Millisecond)
			}
			want := record("\x1b[91;3u") + record(start) + record(body)
			if out.String() != want {
				t.Errorf("split at %d: expected independent Alt+[ followed by one paste", cut)
			}
		}
	})
}

func TestOrderedSplitPasteReset(t *testing.T) {
	const start = "\x9b200~"
	for _, tc := range []struct{ name, key, want string }{
		{"alt bracket", "x\x1b[", "x\x1b[91;3u"},
		{"explicit escape", bracket.Escape, bracket.Escape},
		{"text", "Л200~", "Л200~"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			s := &server{ordered: true, ctl: &out}
			s.input.Lock()
			defer s.input.Unlock()
			if err := s.input.write(s.inputWriter(), []byte(tc.key+start[:3])); err != nil {
				t.Fatal(err)
			}
			if err := s.resetInput(); err != nil {
				t.Fatal(err)
			}
			if out.String() != CtlInput+hex.EncodeToString([]byte(tc.want))+"\n" {
				t.Fatal("key changed or incomplete marker escaped on reset")
			}
		})
	}
}

func TestRawAltBracketBeforeSplitPaste(t *testing.T) {
	const first, rest = "\x1b[\x9b20", "0~A\x9b201~"
	synctest.Test(t, func(t *testing.T) {
		var in clientInput
		var out bytes.Buffer
		writeClientInput(t, &in, &out, first)
		writeClientInput(t, &in, &out, rest)
		if out.String() != first+rest {
			t.Fatal("raw pty input changed")
		}
	})
}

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
