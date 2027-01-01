package tui

import (
	"bytes"
	"encoding/hex"
	"io"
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
		checkKeySplits(t, raw, want)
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
	for _, tc := range []struct {
		raw  string
		code rune
		mod  uv.KeyMod
	}{
		{"[OA", uv.KeyUp, uv.ModShift},
		{"[OD", uv.KeyLeft, uv.ModShift},
		{"[Oa", uv.KeyUp, uv.ModCtrl | uv.ModAlt},
		{"[Od", uv.KeyLeft, uv.ModCtrl | uv.ModAlt},
		{"\x1b[OA", uv.KeyUp, uv.ModAlt | uv.ModShift},
		{"\x1b[Od", uv.KeyLeft, uv.ModCtrl | uv.ModAlt},
		{"\x1b[[A", uv.KeyF1, uv.ModAlt},
		{"[7$", uv.KeyHome, uv.ModShift},
		{"[8$", uv.KeyEnd, uv.ModShift},
		{"\x1b[7$", uv.KeyHome, uv.ModAlt | uv.ModShift},
	} {
		key := uv.KeyPressEvent{Code: tc.code, Mod: tc.mod}
		checkKeySplits(t, "\x1b"+tc.raw+"z", key, uv.KeyPressEvent{Code: 'z', Text: "z"})
	}
}

func checkKeySplits(t *testing.T, raw string, want ...uv.KeyPressEvent) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		for cut := range len(raw) + 1 {
			r, first := splitKeyReader(t, raw, cut, time.Millisecond)
			events := legacyEvents(t, io.MultiReader(bytes.NewReader(first), r))
			if len(events) != len(want) {
				t.Fatalf("%q split at %d: got %d events, want %d", raw, cut, len(events), len(want))
			}
			for i, key := range want {
				if got := <-events; got != key {
					t.Fatalf("%q split at %d, event %d: got %v, want %v", raw, cut, i, got, key)
				}
			}
		}
	})
}

func TestConsoleKeyDeadline(t *testing.T) {
	const deadline = 20 * time.Millisecond
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			cut  int
			gap  time.Duration
			want string
		}{
			{1, deadline - 1, "\x1bOP"},
			{1, deadline, "\x1b[27u[[A"},
			{2, deadline - 1, "\x1bOP"},
			{2, deadline, "\x1b[91;3u[A"},
		} {
			got, err := io.ReadAll(unicodeReader(t, "\x1b[[A", tc.cut, tc.gap))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Fatalf("F1 split at %d after %v: got %q, want %q", tc.cut, tc.gap, got, tc.want)
			}
		}
	})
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
