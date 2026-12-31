package tui

import (
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
)

func checkPaneScroll(t *testing.T, p *pane, wantOn bool, wantOff int) {
	t.Helper()
	if pos := p.scr.scrollPos(); pos.on != wantOn || pos.offset != wantOff {
		t.Fatalf("scroll %v offset %d, want %v offset %d", pos.on, pos.offset, wantOn, wantOff)
	}
}

func TestScrollKey(t *testing.T) {
	p := mkPane("example.com", true, 0)
	t.Cleanup(p.scr.close)
	_, _ = p.scr.Write([]byte(numbered(1, 30)))
	for _, tc := range []struct {
		keys   []tea.KeyPressMsg
		offset int
		exit   bool
	}{
		{[]tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeyUp}, digitKey("k")}, 11, false},
		{[]tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeyDown}, digitKey("j")}, 9, false},
		{[]tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeyPgUp}, digitKey("b"), tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}}, 14, false},
		{[]tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeyPgDown}, digitKey("f"), tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}}, 6, false},
		{[]tea.KeyPressMsg{tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}}, 12, false},
		{[]tea.KeyPressMsg{tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}}, 8, false},
		{[]tea.KeyPressMsg{digitKey("g"), tea.KeyPressMsg{Code: tea.KeyHome}}, 25, false},
		{[]tea.KeyPressMsg{digitKey("G"), tea.KeyPressMsg{Code: tea.KeyEnd}}, 0, false},
		{[]tea.KeyPressMsg{digitKey("q"), tea.KeyPressMsg{Code: tea.KeyEsc}, tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}}, 0, true},
		{[]tea.KeyPressMsg{digitKey("x")}, 10, false},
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
	up := pointerReport(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	down := pointerReport(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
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
		event pointerEvent
		want  int
	}{
		{pointerReport(tea.MouseMotionMsg{Button: tea.MouseWheelUp}), 1},
		{pointerReport(tea.MouseClickMsg{Button: tea.MouseRight}), 1},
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
		{20, tea.MouseWheelUp, 0},
		{21, tea.MouseWheelUp, 3},
		{21, tea.MouseWheelUp, 6},
		{21, tea.MouseWheelUp, 7},
		{21, tea.MouseWheelDown, 4},
		{21, tea.MouseWheelDown, 1},
		{21, tea.MouseWheelDown, 0},
		{21, tea.MouseWheelDown, 0},
	} {
		m.wheel(pointerReport(tea.MouseClickMsg{X: tc.x, Y: 1, Button: tc.button}))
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
			for _, b := range []tea.MouseButton{tea.MouseWheelDown, tea.MouseWheelUp} {
				m.wheel(pointerReport(tea.MouseClickMsg{X: 21, Y: 1, Button: b}))
				if p.scr.scrollPos().on {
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
