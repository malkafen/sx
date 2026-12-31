package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestTextScrollSteps(t *testing.T) {
	for _, tc := range []struct {
		height int
		msg    tea.Msg
		want   int
	}{
		{0, tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl}, 8},
		{5, tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl}, 8},
		{5, tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}, 6},
		{5, tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl}, 12},
		{5, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}, 2},
		{5, tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}, 9},
		{5, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}, 5},
		{1, tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}, 8},
		{1, tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}, 6},
		{5, digitKey("оо"), 9},
		{5, digitKey("л"), 6},
		{5, tea.PasteMsg{Content: "jj"}, 7},
		{5, tea.KeyPressMsg{Text: "jj", Mod: tea.ModAlt}, 7},
		{5, tea.KeyPressMsg{Code: 'j', Text: "j", Mod: tea.ModAlt}, 7},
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
	check := func(key tea.KeyPressMsg, want int) {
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
	check(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}, 0)
}

func TestTextDismiss(t *testing.T) {
	for _, tc := range []struct {
		key  tea.KeyPressMsg
		want int
	}{
		{tea.KeyPressMsg{Code: tea.KeyEsc}, 0},
		{tea.KeyPressMsg{Code: tea.KeyEnter}, 0},
		{tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}, 0},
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
