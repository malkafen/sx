package tui

import (
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

const controlPaste = ansi.BracketedPasteStart + "A" + ansi.BracketedPasteEnd

func TestPasteControlAltBracket(t *testing.T) {
	const raw = "\x1b]1" + controlPaste
	for cut := range len(raw) + 1 {
		wire := readDelayed(t, raw[:cut], time.Millisecond, raw[cut:])
		events := legacyEvents(t, strings.NewReader(wire))
		if <-events != (uv.KeyPressEvent{Code: ']', Mod: uv.ModAlt}) ||
			<-events != (uv.KeyPressEvent{Code: '1', Text: "1"}) {
			t.Fatalf("split at %d lost Alt+] or digit", cut)
		}
		checkControlPaste(t, events)
	}
}

func checkControlPaste(t *testing.T, events <-chan uv.Event) {
	t.Helper()
	if <-events != (uv.PasteStartEvent{}) || <-events != (uv.PasteEvent{Content: "41"}) ||
		<-events != (uv.PasteEndEvent{}) || len(events) != 0 {
		t.Fatal("expected exactly one bracketed paste")
	}
}

func TestAttachedPasteControlAltBracket(t *testing.T) {
	const raw = "\x1b]1" + controlPaste
	for cut := range len(raw) + 1 {
		m := loginInput(t, inputRecord(raw[:cut])+inputRecord(raw[cut:]))
		got := m.conn.typed
		if len(got) != 3 || got[0] != (tea.KeyPressMsg{Code: ']', Mod: tea.ModAlt}) ||
			got[1] != (tea.KeyPressMsg{Code: '1', Text: "1"}) || got[2] != (tea.PasteMsg{Content: "A"}) {
			t.Fatalf("split at %d altered attached keys or paste", cut)
		}
	}
}

func TestPasteControlReplies(t *testing.T) {
	for _, reply := range []string{
		"\x1b]11;rgb:1111/2222/3333\x07", "\x1b]10;rgb:1111/2222/3333\x1b\\",
		"\x1b]1\x1b\\", "\x1bP>|version\x1b\\", "\x1b_Gi=1;OK\x1b\\", "\x1b^message\x1b\\",
	} {
		raw := reply + controlPaste
		for cut := range len(reply) + 1 {
			var r pasteReader
			wire := r.encode(nil, []byte(raw[:cut]))
			wire = append(wire, r.encode(nil, []byte(raw[cut:]))...)
			if !strings.HasPrefix(string(wire), reply) {
				t.Fatalf("changed terminal reply at split %d", cut)
			}
			events := legacyEvents(t, strings.NewReader(string(wire)))
			if _, key := (<-events).(uv.KeyPressEvent); key {
				t.Fatalf("terminal reply became a key at split %d", cut)
			}
			checkControlPaste(t, events)
		}
	}
}

func TestPasteControlInterruptedReplies(t *testing.T) {
	for _, prefix := range []string{
		"\x1b]11;rgb:1234", "\x1b]52;c;" + strings.Repeat("x", 4096),
		"\x1b_Gi=1", "\x9emessage", "\x98message", "\x1bP>|version",
	} {
		for _, cut := range []int{0, 1, 2, len(prefix), len(prefix) + 1} {
			raw := prefix + controlPaste
			var r pasteReader
			wire := r.encode(nil, []byte(raw[:cut]))
			wire = append(wire, r.encode(nil, []byte(raw[cut:]))...)
			events := legacyEvents(t, strings.NewReader(string(wire)))
			if prefix[1] == 'P' {
				checkControlVersion(t, <-events)
			}
			checkControlPaste(t, events)
		}
	}
}

func checkControlVersion(t *testing.T, event uv.Event) {
	t.Helper()
	if _, ok := event.(uv.TerminalVersionEvent); !ok {
		t.Fatalf("unexpected DCS event %T", event)
	}
}

func TestPasteControlShortCSI(t *testing.T) {
	raw := "\x1b]9\x9b200~A\x9b201~"
	events := legacyEvents(t, strings.NewReader(readTerminal(t, raw)))
	if <-events != (uv.KeyPressEvent{Code: ']', Mod: uv.ModAlt}) ||
		<-events != (uv.KeyPressEvent{Code: '9', Text: "9"}) {
		t.Fatal("lost Alt+] or digit before 8-bit CSI")
	}
	checkControlPaste(t, events)
}

func TestPasteControlShortString(t *testing.T) {
	for _, prefix := range []string{"\x9d11;rgb:aa", "\x9fGi=1", "\x9er", "\x98r"} {
		for _, paste := range []string{controlPaste, "\x9b200~A\x9b201~"} {
			raw := prefix + paste
			events := legacyEvents(t, strings.NewReader(readTerminal(t, raw)))
			checkControlPaste(t, events)
		}
	}
}

func TestPasteControlDigits(t *testing.T) {
	for _, prefix := range []string{"\x1b]42", "\x1b]1234"} {
		wire := readTerminal(t, prefix+controlPaste)
		events := legacyEvents(t, strings.NewReader(wire))
		if <-events != (uv.KeyPressEvent{Code: ']', Mod: uv.ModAlt}) {
			t.Fatal("lost Alt+]")
		}
		for _, r := range prefix[2:] {
			if <-events != (uv.KeyPressEvent{Code: r, Text: string(r)}) {
				t.Fatal("lost digit")
			}
		}
		checkControlPaste(t, events)
	}
}

func TestPasteControlUTF8(t *testing.T) {
	for _, text := range []string{"Н1", "П1", "О1", "И1", "А1", "👩\u200d💻", "🇩🇪", "里", "𝄞", "🐛", "🏖"} {
		if wire := readTerminal(t, text+controlPaste); wire != text+ansi.BracketedPasteStart+"41"+ansi.BracketedPasteEnd {
			t.Fatalf("UTF-8 interpreted as a control string: %q", wire)
		}
	}
}

func controlStream(t *testing.T) (func(string), <-chan uv.Event, func()) {
	t.Helper()
	var enc pasteReader
	r, w := io.Pipe()
	events := make(chan uv.Event, 16)
	go func() {
		defer close(events)
		if err := uv.NewTerminalReader(r, "xterm").StreamEvents(t.Context(), events); err != nil {
			t.Error(err)
		}
	}()
	send := func(s string) {
		t.Helper()
		if _, err := w.Write(enc.encode(nil, []byte(s))); err != nil {
			t.Fatal(err)
		}
	}
	return send, events, func() {
		w.Close()
		synctest.Wait()
	}
}

func TestPasteControlResolvedAlt(t *testing.T) {
	for _, key := range "]PX^_" {
		t.Run(string(key), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				send, events, finish := controlStream(t)
				defer finish()
				send("\x1b" + string(key))
				want := uv.KeyPressEvent{Code: key, Mod: uv.ModAlt}
				if key == 'P' || key == 'X' {
					want.Code, want.Mod = key+('a'-'A'), uv.ModAlt|uv.ModShift
				}
				if got := <-events; got != want {
					t.Fatalf("expected Alt+%c, got %v", key, got)
				}
				next := "a"
				if key == ']' {
					next = "1"
				}
				send(next)
				if got := <-events; got != (uv.KeyPressEvent{Code: rune(next[0]), Text: next}) {
					t.Fatalf("wrong key after Alt+%c: %v", key, got)
				}
				send(controlPaste)
				synctest.Wait()
				checkControlPaste(t, events)
			})
		})
	}
}

func TestPasteControlLateReply(t *testing.T) {
	for _, seq := range []string{"\x1b]11;rgb:a", "\x1bP>|version", "\x1b_Gi=1", "\x1b^x"} {
		for _, paste := range []string{controlPaste, "\x9b200~A\x9b201~"} {
			synctest.Test(t, func(t *testing.T) {
				send, events, finish := controlStream(t)
				send(seq)
				time.Sleep(3 * uv.DefaultEscTimeout)
				send(paste)
				finish()
				for event := range events {
					switch event.(type) {
					case uv.UnknownEvent:
						continue
					case uv.PasteStartEvent:
						if <-events != (uv.PasteEvent{Content: "41"}) || <-events != (uv.PasteEndEvent{}) || len(events) != 0 {
							t.Fatal("expected one intact paste")
						}
						return
					default:
						t.Fatalf("unexpected event %T", event)
					}
				}
				t.Fatal("lost paste")
			})
		}
	}
}
