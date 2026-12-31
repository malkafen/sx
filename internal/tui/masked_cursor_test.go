package tui

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/textinput"
)

func TestMaskedCursorScroll(t *testing.T) {
	in := newInput()
	in.Prompt = ""
	in.EchoMode = textinput.EchoPassword
	in.EchoCharacter = '•'
	in.Focus()
	for _, tc := range []struct {
		data             string
		width, pos, want int
	}{
		{"abcdefghij", 5, 7, 2},
		{"界a", 8, 1, 2},
		{"e\u0301b", 8, 2, 1},
	} {
		in.SetWidth(tc.width)
		in.SetValue(tc.data)
		in.CursorEnd()
		in.SetCursor(tc.pos)
		v := withCursor(inputView(in))
		if v.Cursor == nil || v.Cursor.X != tc.want || strings.Trim(v.Content, "• ") != "" {
			t.Errorf("width %d, pos %d: got cursor %+v, want x=%d and masked text", tc.width, tc.pos, v.Cursor, tc.want)
		}
	}
}
