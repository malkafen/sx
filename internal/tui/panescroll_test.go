package tui

import (
	"testing"
	"testing/synctest"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
)

func checkPaneScroll(t *testing.T, p *pane, wantOn bool, wantOff int) {
	t.Helper()
	if on, off, _, _ := p.scr.scrollPos(); on != wantOn || off != wantOff {
		t.Fatalf("scroll %v offset %d, want %v offset %d", on, off, wantOn, wantOff)
	}
}

func TestScrollKey(t *testing.T) {
	p := mkPane("example.com", true, 0)
	t.Cleanup(p.scr.close)
	_, _ = p.scr.Write([]byte(numbered(1, 30)))
	key := func(k tea.KeyType) tea.KeyMsg { return tea.KeyMsg{Type: k} }
	for _, tc := range []struct {
		keys   []tea.KeyMsg
		offset int
		exit   bool
	}{
		{[]tea.KeyMsg{key(tea.KeyUp), digitKey("k")}, 11, false},
		{[]tea.KeyMsg{key(tea.KeyDown), digitKey("j")}, 9, false},
		{[]tea.KeyMsg{key(tea.KeyPgUp), digitKey("b"), key(tea.KeyCtrlB)}, 14, false},
		{[]tea.KeyMsg{key(tea.KeyPgDown), digitKey("f"), key(tea.KeyCtrlF), key(tea.KeySpace)}, 6, false},
		{[]tea.KeyMsg{key(tea.KeyCtrlU)}, 12, false},
		{[]tea.KeyMsg{key(tea.KeyCtrlD)}, 8, false},
		{[]tea.KeyMsg{digitKey("g"), key(tea.KeyHome)}, 25, false},
		{[]tea.KeyMsg{digitKey("G"), key(tea.KeyEnd)}, 0, false},
		{[]tea.KeyMsg{digitKey("q"), key(tea.KeyEsc), key(tea.KeyEnter), key(tea.KeyCtrlC)}, 0, true},
		{[]tea.KeyMsg{digitKey("x")}, 10, false},
	} {
		for _, k := range tc.keys {
			t.Run(k.String(), func(t *testing.T) {
				p.scr.setScroll(false)
				p.scr.setScroll(true)
				p.scr.scrollBy(10)
				if got := p.scrollKey(k); got != tc.exit {
					t.Errorf("exit %v, want %v", got, tc.exit)
				}
				checkPaneScroll(t, p, !tc.exit, tc.offset)
			})
		}
	}
}

func TestWheelListAndOverlays(t *testing.T) {
	m := &model{shown: make([]app.HostView, 3), cur: 1}
	up := tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp}
	down := tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown}
	window := &text{lines: make([]string, 12), h: 5, top: 2}
	m.ov = window
	m.wheel(down)
	if window.top != 5 || m.cur != 1 {
		t.Fatalf("text down: top %d, cursor %d", window.top, m.cur)
	}
	m.wheel(up)
	if window.top != 2 || m.cur != 1 {
		t.Fatalf("text up: top %d, cursor %d", window.top, m.cur)
	}
	u := &menu{items: make([]menuItem, 3), cur: 1}
	m.ov = u
	m.wheel(down)
	if m.ov != u || u.cur != 1 || m.cur != 1 {
		t.Fatal("wheel moved the menu or the list behind it")
	}
	m.ov = nil
	for _, tc := range []struct {
		event tea.MouseMsg
		want  int
	}{
		{tea.MouseMsg{Action: tea.MouseActionMotion, Button: tea.MouseButtonWheelUp}, 1},
		{tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonRight}, 1},
		{up, 0}, {up, 0}, {down, 1}, {down, 2}, {down, 2},
	} {
		m.wheel(tc.event)
		if m.cur != tc.want {
			t.Fatalf("%v: cursor %d, want %d", tc.event, m.cur, tc.want)
		}
	}
	m.shown, m.cur = nil, 0
	m.wheel(down)
	if m.cur != 0 {
		t.Errorf("empty list: cursor %d", m.cur)
	}
}

func TestWheelAcrossSplit(t *testing.T) {
	m, left, right := mousePanes(t)
	for _, p := range []*pane{left, right} {
		_, _ = p.scr.Write([]byte(numbered(1, 12)))
		p.scr.setScroll(true)
		p.scr.setScroll(false)
	}
	if m.paneAt(m.tab(), 20, 0) != nil {
		t.Fatal("border belongs to a pane")
	}
	for _, tc := range []struct {
		x      int
		button tea.MouseButton
		offset int
	}{
		{20, tea.MouseButtonWheelUp, 0},
		{21, tea.MouseButtonWheelUp, 3},
		{21, tea.MouseButtonWheelUp, 6},
		{21, tea.MouseButtonWheelUp, 7},
		{21, tea.MouseButtonWheelDown, 4},
		{21, tea.MouseButtonWheelDown, 1},
		{21, tea.MouseButtonWheelDown, 0},
		{21, tea.MouseButtonWheelDown, 0},
	} {
		m.wheel(tea.MouseMsg{X: tc.x, Y: 1, Action: tea.MouseActionPress, Button: tc.button})
		checkPaneScroll(t, left, false, 0)
		checkPaneScroll(t, right, tc.offset > 0, tc.offset)
		if m.tab().focus != left {
			t.Fatal("wheel moved focus")
		}
	}
}

func TestWheelAlternateScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, _, p := mousePanes(t)
		var in syncBuf
		p.scr.connect(&in)
		_, _ = p.scr.Write([]byte(numbered(1, 12) + "\x1b[?1049h"))
		for _, done := range []bool{false, true} {
			p.done = done
			for _, b := range []tea.MouseButton{tea.MouseButtonWheelDown, tea.MouseButtonWheelUp} {
				m.wheel(tea.MouseMsg{X: 21, Y: 1, Action: tea.MouseActionPress, Button: b})
				if on, _, _, _ := p.scr.scrollPos(); on {
					t.Fatalf("alternate screen scrolled, done %v", done)
				}
			}
			synctest.Wait()
			want := "\x1b[B\x1b[B\x1b[B\x1b[A\x1b[A\x1b[A"
			if done {
				want = ""
			}
			in.take(t, want)
		}
	})
}
