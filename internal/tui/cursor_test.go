package tui

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
)

func TestInputViewGraphemes(t *testing.T) {
	in := newPrompt("rename", "name", false).in
	in.Prompt = "search: "
	for _, tc := range []struct {
		unit  string
		cells int
	}{{"a", 1}, {"Ж", 1}, {"界", 2}, {"🇦🇶", 2}} {
		in.SetValue(strings.Repeat(tc.unit, 64) + "xy")
		in.CursorEnd()
		for _, w := range []int{5, 6, 7, 8, 9, 11, 21, 61, 62} {
			setInputWidth(&in, w)
			want := in.Prompt + strings.Repeat(tc.unit, (w-2)/tc.cells) + "xy" + cellMark(0)
			if got := strings.TrimRight(inputView(in), " "); got != want {
				t.Errorf("width %d: got %q, want %q", w, got, want)
			}
		}
	}
	in.EchoMode = textinput.EchoPassword
	in.EchoCharacter = '•'
	setInputWidth(&in, 5)
	if v := inputView(in); v != in.Prompt+strings.Repeat("•", 5)+cellMark(0)+" " {
		t.Fatalf("masked input: %q", v)
	}
}

func TestWithCursor(t *testing.T) {
	v := withCursor("tabs\n\x1b[1mab\x1b[m" + cellMark(5) + "c" + cellMark(0) + "\nend")
	if v != "\x1b_sxp;1;2;5\x1b\\tabs\n\x1b[1mab\x1b[mc\nend" {
		t.Fatalf("%q", v)
	}
	if v := withCursor("a\nb"); v != "\x1b_sxp\x1b\\a\nb" {
		t.Fatalf("hidden: %q", v)
	}
}

func TestInputView(t *testing.T) {
	in := textinput.New()
	in.Placeholder = "type"
	_ = in.Cursor.SetMode(cursor.CursorHide)
	if strings.Contains(inputView(in), "\x1b_") {
		t.Fatal("a blurred input shows the cursor")
	}
	in.Focus()
	if v := inputView(in); !strings.HasPrefix(withCursor(v), "\x1b_sxp;0;2;0") {
		t.Fatalf("placeholder: %q", v)
	}
	in.SetValue("abc")
	in.SetCursor(1)
	if v := withCursor(inputView(in)); !strings.HasPrefix(v, "\x1b_sxp;0;3;0") || strings.Contains(v, "7m") {
		t.Fatalf("value: %q", v)
	}
}

// TestCursorOut covers the cursor after each frame: hidden while drawing,
// placed and shown with the pane's shape, hidden without a position,
// synchronized frames with autowrap off,
// other writes untouched, and autowrap and the default shape back at the end.
func TestCursorOut(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	o := newCursorOut(f)
	written := func() string {
		b, _ := os.ReadFile(f.Name())
		_ = f.Truncate(0)
		_, _ = f.Seek(0, 0)
		return string(b)
	}
	// a frame: autowrap off, synchronized, the cursor hidden while drawing
	frame := func(s string) string { return "\x1b[?7l\x1b[?2026h\x1b[?25l" + s + "\x1b[?2026l" }
	for _, c := range []struct{ in, want string }{
		{"\x1b[?1002h", "\x1b[?1002h"},
		{"\x1b[H\x1b_sxp;1;4;0\x1b\\top\r\nx", frame("\x1b[Htop\r\nx\x1b[2;5H\x1b[?25h")},
		{"\x1b[H\nx", frame("\x1b[H\nx\x1b[2;5H\x1b[?25h")}, // first line unchanged: same place
		{"\x1b[H\x1b_sxp;0;0;6\x1b\\t", frame("\x1b[Ht\x1b[6 q\x1b[H\x1b[?25h")},
		{"\x1b[H\x1b_sxp;0;1;0\x1b\\t", frame("\x1b[Ht\x1b[0 q\x1b[1;2H\x1b[?25h")},
		{"\x1b[H\x1b_sxp\x1b\\t", frame("\x1b[Ht")},
		{"\x1b[H\x1b_sxp;0;0;2\x1b\\t", frame("\x1b[Ht\x1b[2 q\x1b[H\x1b[?25h")},
	} {
		if n, err := o.Write([]byte(c.in)); n != len(c.in) || err != nil {
			t.Fatal(n, err)
		}
		if got := written(); got != c.want {
			t.Fatalf("%q: got %q, want %q", c.in, got, c.want)
		}
	}
	o.restore()
	if got := written(); got != "\x1b[?7h\x1b[0 q" {
		t.Fatalf("restore %q", got)
	}
}

func TestListFrameClearsBelowBorder(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	for _, h := range []int{24, 11, 9} {
		sized(m, 60, h)
		v := m.View()
		if got := strings.Count(v, "\n") + 1; got != h {
			t.Fatalf("frame has %d rows, want %d", got, h)
		}
		if h > 9 && !strings.HasSuffix(v, "\n") {
			t.Fatal("no blank row below the bottom border")
		}
	}
}
