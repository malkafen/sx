package tui

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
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
	if v.Content != "tabs\n\x1b[1mab\x1b[mc\nend" || v.Cursor == nil || v.Cursor.X != 2 || v.Cursor.Y != 1 || v.Cursor.Shape != tea.CursorBar || !v.Cursor.Blink {
		t.Fatalf("%q, cursor %+v", v.Content, v.Cursor)
	}
	if v := withCursor("a\nb"); v.Cursor != nil || v.Content != "a\nb" {
		t.Fatalf("hidden: %+v", v)
	}
}

func TestInputView(t *testing.T) {
	in := newInput()
	in.Placeholder = "type"
	if strings.Contains(inputView(in), "\x1b_") {
		t.Fatal("a blurred input shows the cursor")
	}
	in.Focus()
	if v := withCursor(inputView(in)); v.Cursor == nil || v.Cursor.X != 2 || v.Cursor.Y != 0 {
		t.Fatalf("placeholder: %+v", v)
	}
	in.SetValue("abc")
	in.SetCursor(1)
	if v := withCursor(inputView(in)); v.Cursor == nil || v.Cursor.X != 3 || v.Cursor.Y != 0 || strings.Contains(v.Content, "7m") {
		t.Fatalf("value: %+v", v)
	}
}

func TestCursorStyles(t *testing.T) {
	for shape := 0; shape <= 6; shape++ {
		v := withCursor("界" + cellMark(shape) + " ")
		c := v.Cursor
		if c == nil || c.X != 2 || c.Y != 0 || v.Content != "界 " {
			t.Fatalf("shape %d: %+v", shape, v)
		}
		code := 2 * int(c.Shape+1)
		if c.Blink {
			code--
		}
		if code != shape {
			t.Errorf("shape %d became %d", shape, code)
		}
	}
}

func TestListFrameClearsBelowBorder(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	for _, h := range []int{24, 11, 9} {
		sized(m, 60, h)
		v := m.View().Content
		if got := strings.Count(v, "\n") + 1; got != h {
			t.Fatalf("frame has %d rows, want %d", got, h)
		}
		if h > 9 && !strings.HasSuffix(v, "\n") {
			t.Fatal("no blank row below the bottom border")
		}
	}
}
