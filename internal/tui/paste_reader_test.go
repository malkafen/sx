package tui

import (
	"encoding/hex"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestLiteralTerminalPaste(t *testing.T) {
	const open, close = ansi.BracketedPasteStart, ansi.BracketedPasteEnd
	const text = "a\x1b[O\x1b[I\x1b[97;1u\x1b[31m界\x1b[0m\x1b[200~\nЛ201~\ufffd"
	for _, pair := range [][2]string{{open, close}, {"\x9b200~", "\x9b201~"}, {"\x9b200~", close}} {
		const before = "Л200~\x1b[O\x1b[I"
		encoded := hex.EncodeToString([]byte(text))
		data := before + pair[0] + text + pair[1] + "end"
		want := before + pair[0] + encoded + pair[1] + "end"
		for cut := range len(data) + 1 {
			var in pasteReader
			got := in.encode(nil, []byte(data[:cut]))
			got = in.encode(got, []byte(data[cut:]))
			if in.open || string(got) != want {
				t.Fatalf("markers %q split at %d: got %q", pair, cut, got)
			}
		}
		var out terminalOutput
		msg := out.clientModes(nil, tea.PasteMsg{Content: encoded})
		if msg.(tea.PasteMsg).Content != text {
			t.Error("paste changed")
		}
	}
}

func TestPasteReaderAcrossReads(t *testing.T) {
	const open, close = ansi.BracketedPasteStart, ansi.BracketedPasteEnd
	body := strings.Repeat("\x1b[201X\x1b\x1b[200~Л\n", 512)
	raw := open + body + close + open + close
	want := open + hex.EncodeToString([]byte(body)) + close + open + close
	var in pasteReader
	var got []byte
	for _, b := range []byte(raw) {
		got = in.encode(got, []byte{b})
	}
	if string(got) != want {
		t.Errorf("encoded %d bytes, want %d", len(got), len(want))
	}
}

func TestExpiredInputPrefix(t *testing.T) {
	for _, prefix := range []string{"\x1b", "\x1b[", "\x1b[2", "\x1b[20", "\x1b[200", "\x9b2", "\x9b200"} {
		var r pasteReader
		got := r.finishPrefix(r.encode(nil, []byte("text"+prefix)))
		if prefix == "\x1b" {
			if k := decodeKey(t, string(got[4:])); k.Code != tea.KeyEsc {
				t.Errorf("got %v, want escape", k)
			}
		} else if prefix == "\x1b[" {
			if k := decodeKey(t, string(got[4:])); k.Code != '[' || k.Mod&tea.ModAlt == 0 {
				t.Errorf("got %v, want alt+[", k)
			}
		} else if string(got) != "text" {
			t.Errorf("partial CSI reached decoder: %q", got)
		}
		rest := "0~4142"
		if after := r.encode(nil, []byte(rest)); string(after) != rest || r.open {
			t.Errorf("prefix %q captured next key", prefix)
		}
	}
}

func TestDelayedPasteDestination(t *testing.T) {
	wire := readDelayed(t, "\x1b", 200*time.Millisecond, "[200~/def"+ansi.BracketedPasteEnd)
	reader := uv.NewTerminalReader(strings.NewReader(wire), "xterm")
	events := make(chan uv.Event, len(wire)+1)
	if err := reader.StreamEvents(t.Context(), events); err != nil {
		t.Fatal(err)
	}
	close(events)
	synctest.Test(t, func(t *testing.T) {
		search := &model{w: 80, h: 24, filter: newInput()}
		search.search(true)
		search.filter.SetValue("abc")
		search.filter.CursorEnd()
		m, pane, _ := mousePanes(t)
		var input strings.Builder
		pane.scr.connect(&input)
		var out terminalOutput
		for event := range events {
			var msg tea.Msg
			switch e := event.(type) {
			case uv.PasteStartEvent:
				msg = tea.PasteStartMsg(e)
			case uv.PasteEvent:
				msg = out.clientModes(nil, tea.PasteMsg(e))
			case uv.PasteEndEvent:
				msg = tea.PasteEndMsg(e)
			default:
				t.Fatalf("unexpected input event %T", e)
			}
			search.Update(msg)
			m.Update(msg)
		}
		synctest.Wait()
		if !search.typing || search.filter.Value() != "abc/def" {
			t.Error("paste changed search focus or lost text")
		}
		if m.tab().focus != pane || input.String() != "/def" {
			t.Error("paste changed pane focus or input")
		}
	})
}
