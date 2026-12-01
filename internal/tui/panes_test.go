package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestPaneTree(t *testing.T) {
	m := &model{w: 81, h: 22} // panes get 81×21 below the tab bar
	p1, p2, p3 := &pane{}, &pane{}, &pane{}
	tb := &tab{root: &node{p: p1}, focus: p1}
	tb.split(p1, p2, true)
	tb.split(p2, p3, false)
	ar := m.areas(tb)
	if ar[p1] != (rect{0, 0, 40, 21}) || ar[p2] != (rect{41, 0, 40, 11}) || ar[p3] != (rect{41, 11, 40, 10}) {
		t.Fatalf("split: %v", ar)
	}
	if got := m.neighbour(tb, "right"); got != p2 {
		t.Fatal("right of p1 is p2 (top first on a tie)")
	}
	tb.focus = p3
	if m.neighbour(tb, "up") != p2 || m.neighbour(tb, "left") != p1 || m.neighbour(tb, "down") != nil {
		t.Fatal("neighbours of p3")
	}

	tb.remove(p2)
	ar = m.areas(tb)
	if len(ar) != 2 || ar[p3] != (rect{41, 0, 40, 21}) {
		t.Fatalf("remove: %v", ar)
	}

	p4, p5 := &pane{}, &pane{}
	tb.split(p3, p4, true)
	tb.split(p4, p5, true)
	tb.tile() // 4 panes: 2×2
	ar = m.areas(tb)
	if ar[p1] != (rect{0, 0, 40, 11}) || ar[p3] != (rect{41, 0, 40, 11}) || ar[p4] != (rect{0, 11, 40, 10}) || ar[p5] != (rect{41, 11, 40, 10}) {
		t.Fatalf("tile: %v", ar)
	}

	tb.zoom, tb.focus = true, p5
	if ar = m.areas(tb); len(ar) != 1 || ar[p5] != (rect{0, 0, 81, 21}) || tb.titled() {
		t.Fatalf("zoom: %v", ar)
	}

	for _, p := range []*pane{p1, p3, p4, p5} {
		tb.remove(p)
	}
	if tb.root != nil {
		t.Fatal("empty tab keeps a tree")
	}
}

func TestScrollMode(t *testing.T) {
	s := newScreen(20, 5)
	defer s.close()
	var in syncBuf
	s.connect(&in)
	p := &pane{scr: s}
	tb := &tab{root: &node{p: p}, focus: p}
	p.t = tb
	m := &model{w: 60, h: 6, tabs: []*tab{tb}, active: 1}
	_, _ = s.Write([]byte(numbered(1, 30)))
	press := func(k tea.KeyMsg) { m.key(k) }
	runes := func(r string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(r)} }

	press(tea.KeyMsg{Type: tea.KeyCtrlBackslash})
	press(runes("["))
	if v := ansi.Strip(m.View()); !strings.Contains(v, "scroll 0/25") || !strings.Contains(v, "30") {
		t.Fatalf("enter:\n%s", v)
	}
	press(runes("k"))
	press(tea.KeyMsg{Type: tea.KeyPgUp})
	press(runes("x"))
	if v := ansi.Strip(m.View()); !strings.Contains(v, "scroll 5/25") || !strings.Contains(v, "\n21") {
		t.Fatalf("scrolled:\n%s", v)
	}
	press(runes("q"))
	press(runes("y"))
	in.take(t, "y") // only the key typed after leaving reached ssh
	if v := ansi.Strip(m.View()); strings.Contains(v, "scroll") || !strings.Contains(v, "\n26") {
		t.Fatalf("live:\n%s", v)
	}

	press(tea.KeyMsg{Type: tea.KeyCtrlBackslash})
	press(tea.KeyMsg{Type: tea.KeyPgUp}) // enters a page up
	if _, off, _, _ := s.scrollPos(); off != 4 {
		t.Fatalf("prefix pgup: %d", off)
	}
}

func TestWheel(t *testing.T) {
	s := newScreen(20, 5)
	defer s.close()
	var in syncBuf
	s.connect(&in)
	p := &pane{scr: s}
	tb := &tab{root: &node{p: p}, focus: p}
	p.t = tb
	m := &model{w: 60, h: 6, tabs: []*tab{tb}, active: 1}
	_, _ = s.Write([]byte(numbered(1, 30)))
	wheel := func(b tea.MouseButton, y int) {
		m.Update(tea.MouseMsg{X: 1, Y: y, Button: b, Action: tea.MouseActionPress})
	}
	pos := func(want int, on bool) {
		t.Helper()
		if o, off, _, _ := s.scrollPos(); o != on || on && off != want {
			t.Fatalf("scroll %v %d, want %v %d", o, off, on, want)
		}
	}

	wheel(tea.MouseButtonWheelDown, 2)
	pos(0, false)
	wheel(tea.MouseButtonWheelUp, 0) // the tab bar
	pos(0, false)
	wheel(tea.MouseButtonWheelUp, 2)
	wheel(tea.MouseButtonWheelUp, 2)
	pos(6, true)
	wheel(tea.MouseButtonWheelDown, 2)
	pos(3, true)
	wheel(tea.MouseButtonWheelDown, 2) // the bottom leaves the mode
	pos(0, false)

	_, _ = s.Write([]byte("\x1b[?1049h"))
	wheel(tea.MouseButtonWheelUp, 2)
	pos(0, false)
	in.take(t, strings.Repeat("\x1b[A", wheelStep))
}

// TestLendMouse covers the left button inside tmux: sx turns the mouse
// reports off for tmux's selection and back on once copy mode is over.
func TestLendMouse(t *testing.T) {
	m := &model{w: 60, h: 6}
	press := tea.MouseMsg{X: 1, Y: 2, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}
	if m.Update(press); m.lent {
		t.Fatal("lent the mouse outside tmux")
	}
	m.mouse = true
	release := press
	release.Action = tea.MouseActionRelease
	if m.Update(release); m.lent {
		t.Fatal("lent the mouse on a release")
	}
	if _, cmd := m.Update(press); !m.lent || cmd == nil {
		t.Fatalf("press: lent %v", m.lent)
	}
	if _, cmd := m.Update(press); cmd != nil {
		t.Fatal("lent the mouse twice")
	}
	if _, cmd := m.Update(lendMsg{busy: true}); !m.lent || cmd == nil {
		t.Fatal("took the mouse back during copy mode")
	}
	if _, cmd := m.Update(lendMsg{}); m.lent || cmd == nil {
		t.Fatal("kept the mouse off after copy mode")
	}
	drag := press
	drag.Action = tea.MouseActionMotion
	if m.Update(drag); !m.lent {
		t.Fatal("a drag did not lend the mouse")
	}
}
