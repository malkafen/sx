package tui

import (
	"image/color"
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func checkPaddedText(t *testing.T, rows []string, want ...string) {
	t.Helper()
	text := make([]string, len(rows))
	for i, row := range rows {
		text[i] = ansi.Strip(cellRe.ReplaceAllString(row, "|"))
	}
	checkRows(t, text, want...)
}

func checkRowBackground(t *testing.T, row string, start, end int, bg color.Color) {
	t.Helper()
	// A following cell also catches a background that leaks past the row.
	buf := uv.NewScreenBuffer(ansi.StringWidth(row)+1, 1)
	uv.NewStyledString(row+"!").Draw(buf, buf.Bounds())
	for x, c := range buf.Line(0) {
		var want color.Color
		if x >= start && x < end {
			want = bg
		}
		if c.Style.Bg != want {
			t.Errorf("column %d background = %v, want %v", x, c.Style.Bg, want)
		}
	}
}

func TestScreenRowPadding(t *testing.T) {
	s := newScreen(9, 3)
	defer s.close()
	writeScreen(t, s, "界  z\r\n\x1b[44m  \x1b[m\x1b[9G")
	rows := s.lines(true)
	checkPaddedText(t, rows, "界  z", strings.Repeat(" ", 8)+"| ", "")
	if cellRe.FindString(rows[1]) != cellMark(0) {
		t.Fatal("expected the default cursor on the padded row")
	}
	checkRowBackground(t, rows[1], 0, 2, ansi.Blue)
	rows = s.lines(false)
	checkPaddedText(t, rows, "界  z", "  ", "")
	checkRowBackground(t, rows[1], 0, 2, ansi.Blue)

	s.selStart(0, 4)
	s.selTo(0, 8)
	rows = s.lines(false)
	checkPaddedText(t, rows, "界  z    ", "  ", "")
	checkRowBackground(t, rows[0], 4, 9, selBg)

	writeScreen(t, s, "\r\nnext\r\nlast")
	s.setScroll(true)
	s.scrollBy(1)
	rows = s.lines(true)
	checkPaddedText(t, rows, "界  z    ", "  ", "next")
	checkRowBackground(t, rows[0], 4, 9, selBg)
	checkRowBackground(t, rows[1], 0, 2, ansi.Blue)
	checkRows(t, s.tail(4), "界  z", "", "next", "last")
}

func TestScreenKeyboardBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(12, 3)
		defer s.close()
		var in strings.Builder
		s.connect(&in)
		for _, tc := range []struct {
			k    tea.KeyPressMsg
			want string
		}{
			{tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, " "},
			{tea.KeyPressMsg{Code: tea.KeyTab}, "\t"},
			{tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}, "\x1b[Z"},
			{tea.KeyPressMsg{Code: '@', Mod: tea.ModCtrl}, "\x00"},
			{tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl}, "\n"},
			{tea.KeyPressMsg{Code: tea.KeyBackspace}, "\x7f"},
			{tea.KeyPressMsg{Code: tea.KeyEsc}, "\x1b"},
			{tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl}, "\x1b[1;5C"},
			{tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift}, "\x1b[1;2D"},
			{tea.KeyPressMsg{Code: tea.KeyF1}, "\x1bOP"},
			{tea.KeyPressMsg{Code: tea.KeyF12}, "\x1b[24~"},
			{tea.KeyPressMsg{Text: "Я", Mod: tea.ModAlt}, "\x1bЯ"},
			{tea.KeyPressMsg{Text: "E界e\u0301🌍"}, "E界e\u0301🌍"},
		} {
			s.key(tc.k)
			synctest.Wait()
			if got := in.String(); got != tc.want {
				t.Errorf("%v sent %q, want %q", tc.k, got, tc.want)
			}
			in.Reset()
		}
	})
}
