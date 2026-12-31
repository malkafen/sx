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

func TestLinuxConsoleKeys(t *testing.T) {
	for i := range 5 {
		raw := "\x1b[[" + string(rune('A'+i))
		want := uv.KeyPressEvent{Code: uv.KeyF1 + rune(i)}
		for cut := range len(raw) + 1 {
			wire := readDelayed(t, raw[:cut], time.Millisecond, raw[cut:])
			events := legacyEvents(t, strings.NewReader(wire))
			if got := <-events; got != want || len(events) != 0 {
				t.Fatalf("split %d: got %v, want %v", cut, got, want)
			}
		}
		m := loginInput(t, inputRecord(raw))
		if got := m.conn.typed; len(got) != 1 || got[0] != tea.KeyPressMsg(want) {
			t.Fatalf("console key F%d changed during login", i+1)
		}
		if wire := readTerminal(t, ansi.BracketedPasteStart+raw+ansi.BracketedPasteEnd); wire != ansi.BracketedPasteStart+hex.EncodeToString([]byte(raw))+ansi.BracketedPasteEnd {
			t.Fatal("console key changed inside paste")
		}
	}
}

func TestLegacyAltText(t *testing.T) {
	for _, intro := range []string{"]", "_", "^", "P", "X"} {
		t.Run(intro, func(t *testing.T) {
			raw := "\x1b" + intro + "x"
			for cut := range len(raw) + 1 {
				m := loginInput(t, inputRecord(raw[:cut])+inputRecord(raw[cut:]))
				got := m.conn.typed
				if len(got) != 2 || got[0].(tea.KeyPressMsg).Mod&tea.ModAlt == 0 || got[1].(tea.KeyPressMsg).Text != "x" {
					t.Fatalf("split %d: expected Alt+%s followed by x, got %v", cut, intro, got)
				}
			}
		})
	}
}

func TestLegacyAltBracketTyping(t *testing.T) {
	for _, text := range []string{"x", "1", "123", "abc", "界", "x\r", "1\r", "123\r", "abc\r", "界\r"} {
		raw := "\x1b]" + text
		m := loginInput(t, inputRecord(raw))
		got := m.conn.typed
		if len(got) < 2 || got[0] != (tea.KeyPressMsg{Code: ']', Mod: tea.ModAlt}) {
			t.Errorf("lost Alt+] before %q", text)
			continue
		}
		var rest string
		for _, msg := range got[1:] {
			k := msg.(tea.KeyPressMsg)
			if k.Code == tea.KeyEnter {
				rest += "\r"
			} else {
				rest += k.Text
			}
		}
		if rest != text {
			t.Errorf("typed %q, got %q", text, rest)
		}
	}
}

func TestAlternateKeyReports(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"[OA", "[1;2A"}, {"[OD", "[1;2D"}, {"[Oa", "[1;7A"}, {"[Od", "[1;7D"},
		{"\x1b[OA", "[1;4A"}, {"\x1b[Od", "[1;7D"}, {"\x1b[[A", "[1;3P"},
		{"[7$", "[1;2H"}, {"[8$", "[1;2F"}, {"\x1b[7$", "[1;4H"},
	} {
		raw := "\x1b" + tc.raw + "z"
		for cut := range len(raw) {
			got := legacyEvents(t, strings.NewReader(readDelayed(t, raw[:cut], time.Millisecond, raw[cut:])))
			want := legacyEvents(t, strings.NewReader("\x1b"+tc.want+"z"))
			if <-got != <-want || <-got != <-want || len(got) != 0 {
				t.Errorf("changed %q or next key at split %d", raw, cut)
			}
		}
	}
}

func TestExtendedPaneKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(12, 2)
		defer s.close()
		var input strings.Builder
		s.connect(&input)
		for _, key := range []rune{tea.KeyF13, tea.KeyF20, tea.KeyF63, tea.KeyBegin, tea.KeyKpBegin, tea.KeyFind, tea.KeySelect, tea.KeyCapsLock, tea.KeyMediaPlay, tea.KeyKpDivide} {
			s.key(tea.KeyPressMsg{Code: key})
		}
		synctest.Wait()
		if input.String() != "/" {
			t.Errorf("unexpected key bytes %q", input.String())
		}
	})
}

func TestTerminalReplyIsNotTyping(t *testing.T) {
	for _, raw := range []string{
		"\x1b]11;rgb:1/2/3", "\x1b]52;c;YWJj", "\x1b]10;?\x07", "\x1b]0;title\x1b\\",
		"\x1bP>|version", "\x1b_Gi=1", "\x1b^message\x1b\\", "\x1bXmessage\x1b\\", "\x1b]1\n", "\x1b]1\x03",
	} {
		if legacyTyping(raw) {
			t.Errorf("accepted control string %q as typed keys", raw)
		}
	}
}

func TestConsoleFocusAndPaste(t *testing.T) {
	wire := readDelayed(t, "\x1b[O", 40*time.Millisecond, "A")
	if wire != "\x1b[OA" {
		t.Errorf("delayed key after focus loss changed: %q", wire)
	}
	const raw = "\x1b[[A\x1b[OD\x1b[7$"
	m := loginInput(t, inputRecord(ansi.BracketedPasteStart+raw+ansi.BracketedPasteEnd))
	if got := m.conn.typed; len(got) != 1 || got[0] != (tea.PasteMsg{Content: raw}) {
		t.Errorf("key sequences in paste became input: %v", got)
	}
}

func TestXTermEditingKeys(t *testing.T) {
	for _, tc := range []struct {
		seq string
		key tea.KeyPressMsg
	}{
		{"\x1b[3;2~", tea.KeyPressMsg{Code: tea.KeyDelete, Mod: tea.ModShift}},
		{"\x1b[2;3~", tea.KeyPressMsg{Code: tea.KeyInsert, Mod: tea.ModAlt}},
	} {
		m := loginInput(t, inputRecord(tc.seq))
		if got := m.conn.typed; len(got) != 1 || got[0] != tc.key {
			t.Errorf("%q: got %v, want %v", tc.seq, got, tc.key)
		}
	}
}

func TestInterruptedControlIsNotTyping(t *testing.T) {
	for _, prefix := range []string{"\x9emessage", "\x98message", "\x1b]11;rgb:aa", "\x1b_Gi=1"} {
		m := loginInput(t, inputRecord(prefix)+inputRecord(controlPaste))
		if got := m.conn.typed; len(got) != 1 || got[0] != (tea.PasteMsg{Content: "A"}) {
			t.Fatalf("terminal reply became input before paste: %v", got)
		}
	}
}
