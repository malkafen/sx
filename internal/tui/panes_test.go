package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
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

// TestLendMouse covers a drag inside tmux: sx turns the mouse reports off
// for tmux's selection and back on once copy mode is over.
func TestLendMouse(t *testing.T) {
	m := &model{w: 60, h: 6}
	drag := tea.MouseMsg{X: 1, Y: 2, Button: tea.MouseButtonLeft, Action: tea.MouseActionMotion}
	if m.Update(drag); m.lent {
		t.Fatal("lent the mouse outside tmux")
	}
	m.mouse = true
	for _, a := range []tea.MouseAction{tea.MouseActionPress, tea.MouseActionRelease} {
		e := drag
		e.Action = a
		if m.Update(e); m.lent {
			t.Fatalf("lent the mouse on action %v", a)
		}
	}
	if _, cmd := m.Update(drag); !m.lent || cmd == nil {
		t.Fatalf("drag: lent %v", m.lent)
	}
	if _, cmd := m.Update(drag); cmd != nil {
		t.Fatal("lent the mouse twice")
	}
	if _, cmd := m.Update(lendMsg{busy: true}); !m.lent || cmd == nil {
		t.Fatal("took the mouse back during copy mode")
	}
	if _, cmd := m.Update(lendMsg{}); m.lent || cmd == nil {
		t.Fatal("kept the mouse off after copy mode")
	}
}

// TestClick covers clicks on the tab bar, on panes, on hosts of the list
// and on menu items, at the places where View draws them.
func TestClick(t *testing.T) {
	m := &model{w: 80, h: 20}
	for _, n := range []string{"alpha", "bravo", "charlie"} {
		m.all = append(m.all, app.HostView{Host: config.Host{Name: n, Host: "192.0.2.1"}})
	}
	m.shown = m.all
	mouse := func(a tea.MouseAction, x, y int) {
		m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: a})
	}
	click := func(x, y int) {
		mouse(tea.MouseActionPress, x, y)
		mouse(tea.MouseActionRelease, x, y)
	}
	rowOf := func(s string) int {
		t.Helper()
		for y, l := range strings.Split(ansi.Strip(m.View()), "\n") {
			if strings.Contains(l, s) {
				return y
			}
		}
		t.Fatalf("%q not shown", s)
		return -1
	}

	click(5, rowOf("charlie"))
	if m.cur != 2 {
		t.Fatalf("host click: cur %d", m.cur)
	}
	click(5, rowOf("NAME")) // the header
	if m.cur != 2 {
		t.Fatalf("header click: cur %d", m.cur)
	}
	click(5, rowOf("alpha"))
	m.cur = 2 // moved by a key
	click(5, rowOf("charlie"))
	if m.clickRow != 2 || m.clickAt.IsZero() {
		t.Fatal("clicks on two hosts made a double click")
	}

	p1, p2 := mkPane("db1", true, 0), mkPane("db2", true, 0)
	defer p1.scr.close()
	defer p2.scr.close()
	t1 := &tab{name: "db", num: 1, root: &node{p: p1}, focus: p1}
	t1.split(p1, p2, true)
	t2 := &tab{name: "web", num: 2, root: &node{p: mkPane("web", true, 0)}}
	t2.focus = t2.root.p
	defer t2.focus.scr.close()
	m.tabs = []*tab{t1, t2}
	m.active = 1

	bar := ansi.Strip(m.tabBar())
	col := func(s string) int { return ansi.StringWidth(bar[:strings.Index(bar, s)]) }
	mouse(tea.MouseActionPress, col("2 web"), 0)
	mouse(tea.MouseActionMotion, col("2 web")+3, 0)
	mouse(tea.MouseActionRelease, col("2 web")+3, 0)
	if m.active != 1 {
		t.Fatalf("a drag from a tab label switched to tab %d", m.active)
	}
	mouse(tea.MouseActionPress, col("2 web"), 0)
	mouse(tea.MouseActionMotion, col("2 web")+1, 0) // a shaking hand
	mouse(tea.MouseActionRelease, col("2 web")+1, 0)
	if m.active != 2 {
		t.Fatalf("tab click: active %d", m.active)
	}
	click(1, 0)
	if m.active != 0 {
		t.Fatalf("list tab click: active %d", m.active)
	}
	click(col("1 db"), 0)
	if m.active != 1 {
		t.Fatalf("tab click: active %d", m.active)
	}
	click(m.w-2, 5)
	if t1.focus != p2 {
		t.Fatal("pane click did not focus the right pane")
	}
	click(2, 5)
	if t1.focus != p1 {
		t.Fatal("pane click did not focus the left pane")
	}

	var ran string
	m.ov = &menu{ttl: "pick", items: []menuItem{
		{"first", func(m *model) tea.Cmd { ran = "first"; return nil }},
		{"second", func(m *model) tea.Cmd { ran = "second"; return nil }},
	}}
	click(5, rowOf("second"))
	if ran != "second" || m.ov != nil {
		t.Fatalf("menu click ran %q, overlay %v", ran, m.ov)
	}

	u := &menu{ttl: "long"}
	for i := range 30 {
		u.items = append(u.items, menuItem{fmt.Sprint("item ", i), func(m *model) tea.Cmd { ran = "hidden"; return nil }})
	}
	m.ov, ran = u, ""
	click(5, m.h-2) // below the items shown
	if ran != "" || m.ov == nil {
		t.Fatal("a click below the shown items ran a hidden one")
	}
	m.ov = nil

	m.mouse = true
	m.switchTab(1)
	mouse(tea.MouseActionPress, m.w-2, 5)
	if t1.focus != p2 || !m.lent {
		t.Fatalf("pane press: focus %v, lent %v", t1.focus == p2, m.lent)
	}
}
