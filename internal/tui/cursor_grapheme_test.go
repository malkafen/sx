package tui

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestInputGraphemeSuffix(t *testing.T) {
	for _, tc := range []struct {
		unit  string
		cells int
	}{
		{"a", 1}, {"界", 2}, {"e\u0301", 1}, {"❤️", 2},
		{"🇦🇶", 2}, {"😀", 2}, {"👩‍💻", 2}, {"👍🏽", 2},
	} {
		in := newInput()
		in.Prompt = ""
		in.Focus()
		in.SetValue(strings.Repeat(tc.unit, 20) + "xy")
		for w := 5; w <= 24; w++ {
			setInputWidth(&in, w)
			n := min(20, (w-2)/tc.cells)
			want := strings.Repeat(tc.unit, n) + "xy" + cellMark(0) + strings.Repeat(" ", w-1-n*tc.cells)
			if got := inputView(in); got != want {
				t.Errorf("%q width %d: incorrect suffix or padding", tc.unit, w)
			}
		}
	}
}

func TestSearchHeartCursor(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	sized(m, 60, 20)
	m.search(true)
	m.filter.SetValue("a❤️z")
	for _, want := range []int{14, 13, 12, 11, 10} {
		v := m.View()
		if v.Cursor == nil || v.Cursor.X != want || v.Cursor.Y != 1 {
			t.Errorf("position %d: cursor %+v, want (%d,1)", m.filter.Position(), v.Cursor, want)
		}
		if !strings.Contains(v.Content, "a❤️z") || strings.Contains(v.Content, "\x1b_sxc") {
			t.Fatal("search text or marker leaked into the frame")
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	}
}

func TestInputGraphemeScroll(t *testing.T) {
	const value = "a🇦🇶b👩‍💻c👍🏽d❤️e\u0301f界g😀h"
	in := newInput()
	in.Prompt = ""
	in.Focus()
	in.SetValue(value)
	for w := 5; w <= 12; w++ {
		setInputWidth(&in, w)
		runes := []rune(value)
		for i := -len(runes); i <= len(runes); i++ {
			pos := max(i, -i)
			in.SetCursor(pos)
			v := withCursor(inputView(in))
			visible := strings.TrimRight(v.Content, " ")
			start := strings.Index(value, visible)
			if start < 0 || visible == "" || ansi.StringWidth(v.Content) != w+1 {
				t.Fatalf("width %d position %d: invalid viewport", w, pos)
			}
			checkGraphemeWindow(t, value, start, start+len(visible))
			want := ansi.StringWidth(string(runes[:pos])) - ansi.StringWidth(value[:start])
			if v.Cursor == nil || v.Cursor.X != want || want < 0 || want > w {
				t.Fatalf("width %d position %d: cursor %+v, want x=%d", w, pos, v.Cursor, want)
			}
		}
	}
}

func checkGraphemeWindow(t *testing.T, value string, start, end int) {
	t.Helper()
	for i := 0; i < len(value); {
		cluster, _ := ansi.FirstGraphemeCluster(value[i:], ansi.GraphemeWidth)
		next := i + len(cluster)
		if i < start && start < next || i < end && end < next {
			t.Fatalf("split cluster %q", cluster)
		}
		i = next
	}
}

func TestInputGraphemeMask(t *testing.T) {
	in := newInput()
	in.Prompt = ""
	in.EchoMode = textinput.EchoPassword
	in.EchoCharacter = '•'
	in.Focus()
	in.SetWidth(5)
	in.SetValue("👩‍💻👍🏽❤️xy")
	for pos := in.Position(); pos >= 0; pos-- {
		in.SetCursor(pos)
		v := withCursor(inputView(in))
		if strings.Trim(v.Content, "• ") != "" || ansi.StringWidth(v.Content) != 6 {
			t.Fatalf("position %d: invalid masked viewport", pos)
		}
	}
}
