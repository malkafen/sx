package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestTextScrollSteps(t *testing.T) {
	for _, tc := range []struct {
		height int
		msg    tea.Msg
		want   int
	}{
		{0, tea.KeyMsg{Type: tea.KeyCtrlF}, 8},
		{5, tea.KeyMsg{Type: tea.KeyCtrlJ}, 8},
		{5, tea.KeyMsg{Type: tea.KeyCtrlK}, 6},
		{5, tea.KeyMsg{Type: tea.KeyCtrlF}, 12},
		{5, tea.KeyMsg{Type: tea.KeyCtrlB}, 2},
		{5, tea.KeyMsg{Type: tea.KeyCtrlD}, 9},
		{5, tea.KeyMsg{Type: tea.KeyCtrlU}, 5},
		{1, tea.KeyMsg{Type: tea.KeyCtrlD}, 8},
		{1, tea.KeyMsg{Type: tea.KeyCtrlU}, 6},
		{5, digitKey("оо"), 9},
		{5, digitKey("л"), 6},
		{5, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("jj"), Paste: true}, 7},
		{5, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("jj"), Alt: true}, 7},
		{5, tea.WindowSizeMsg{Height: 10}, 7},
	} {
		tx := &text{lines: make([]string, 20), top: 7}
		m := &model{ov: tx}
		if tc.height > 0 {
			tx.view(80, tc.height)
		}
		if cmd := tx.update(m, tc.msg); cmd != nil || tx.top != tc.want || m.ov != tx {
			t.Fatalf("height %d, message %#v: top %d, want %d, open %t, command %t", tc.height, tc.msg, tx.top, tc.want, m.ov == tx, cmd != nil)
		}
	}
}

func TestTextResizeAtEnd(t *testing.T) {
	tx := &text{lines: textLines("a\nb\nc\nd\ne\nf\ng\nh\ni\nj\n")}
	m := &model{ov: tx}
	check := func(key tea.KeyMsg, want int) {
		t.Helper()
		if cmd := tx.update(m, key); cmd != nil || tx.top != want || m.ov != tx {
			t.Fatalf("%v: top %d, want %d, open %t, command %t", key, tx.top, want, m.ov == tx, cmd != nil)
		}
	}
	tx.view(80, 1)
	check(digitKey("G"), 9)
	if got := tx.view(80, 5); tx.top != 5 || len(got) != 5 || got[0] != "f" || got[4] != "j" {
		t.Fatalf("top after resize %d, lines %q", tx.top, got)
	}
	check(tea.KeyMsg{Type: tea.KeyCtrlB}, 0)
}

func TestTextDismiss(t *testing.T) {
	for _, tc := range []struct {
		key  tea.KeyMsg
		want int
	}{
		{tea.KeyMsg{Type: tea.KeyEsc}, 0},
		{tea.KeyMsg{Type: tea.KeyEnter}, 0},
		{tea.KeyMsg{Type: tea.KeyCtrlC}, 0},
		{digitKey("?"), 0},
		{digitKey("qj"), 0},
		{digitKey("jqj"), 1},
	} {
		tx := &text{lines: make([]string, 10), h: 5}
		m := &model{ov: tx}
		if cmd := tx.update(m, tc.key); cmd != nil || tx.top != tc.want || m.ov != nil {
			t.Fatalf("%v: open %t, top %d, want %d, command %t", tc.key, m.ov != nil, tx.top, tc.want, cmd != nil)
		}
	}
}
