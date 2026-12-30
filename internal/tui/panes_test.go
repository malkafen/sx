package tui

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestPaneTree(t *testing.T) {
	m := &model{w: 81, h: 22} // panes get 81×21 below the tab bar
	p1, p2, p3 := &pane{}, &pane{}, &pane{}
	tb := &tab{root: &node{p: p1}, focus: p1}
	tb.split(p1, p2, true)
	tb.split(p2, p3, false)
	ar := m.areas(tb)
	if ar[p1] != (rect{0, 0, 40, 21}) || ar[p2] != (rect{41, 0, 40, 10}) || ar[p3] != (rect{41, 11, 40, 10}) {
		t.Fatalf("split: %v", ar)
	}
	if got := m.neighbour(tb, "right"); got != p2 {
		t.Fatal("right of p1 is p2 (top first on a tie)")
	}
	tb.focus = p3
	if m.neighbour(tb, "up") != p2 || m.neighbour(tb, "left") != p1 || m.neighbour(tb, "down") != nil {
		t.Fatal("neighbours of p3")
	}

	// prefix h j k l move like the arrows
	m.tabs, m.active = []*tab{tb}, 1
	for _, c := range []struct {
		key  string
		want *pane
	}{{"k", p2}, {"h", p1}, {"l", p2}, {"j", p3}} {
		if m.prefixCmd(digitKey(c.key)); tb.focus != c.want {
			t.Fatalf("prefix %s: wrong pane", c.key)
		}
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
	if ar[p1] != (rect{0, 0, 40, 10}) || ar[p3] != (rect{41, 0, 40, 10}) || ar[p4] != (rect{0, 11, 40, 10}) || ar[p5] != (rect{41, 11, 40, 10}) {
		t.Fatalf("tile: %v", ar)
	}

	tb.zoom, tb.focus = true, p5
	if ar = m.areas(tb); len(ar) != 1 || ar[p5] != (rect{0, 0, 81, 21}) || tb.multi() {
		t.Fatalf("zoom: %v", ar)
	}

	for _, p := range []*pane{p1, p3, p4, p5} {
		tb.remove(p)
	}
	if tb.root != nil {
		t.Fatal("empty tab keeps a tree")
	}
}

func TestPaneFocusEvents(t *testing.T) {
	p1, p2 := &pane{scr: newScreen(20, 5), done: true}, &pane{scr: newScreen(20, 5), done: true}
	defer p1.scr.close()
	defer p2.scr.close()
	var in1, in2 syncBuf
	p1.scr.connect(&in1)
	p2.scr.connect(&in2)
	_, _ = p1.scr.Write([]byte("\x1b[?1004h"))
	_, _ = p2.scr.Write([]byte("\x1b[?1004h"))
	tb := &tab{num: 1, root: &node{p: p1}, focus: p1}
	p1.t = tb
	tb.split(p1, p2, true)
	m := &model{w: 80, h: 20, tabs: []*tab{tb}, active: 1}
	press := func(k tea.KeyMsg) { m.Update(k) }
	prefix := func(k tea.KeyMsg) { press(tea.KeyMsg{Type: tea.KeyCtrlB}); press(k) }

	m.Update(tea.FocusMsg{})
	in1.take(t, "\x1b[I")
	prefix(tea.KeyMsg{Type: tea.KeyRight})
	in1.take(t, "\x1b[O")
	in2.take(t, "\x1b[I")
	prefix(digitKey("o"))
	in2.take(t, "\x1b[O")
	in1.take(t, "\x1b[I")
	m.Update(tea.BlurMsg{})
	in1.take(t, "\x1b[O")
	prefix(tea.KeyMsg{Type: tea.KeyRight})
	m.Update(tea.FocusMsg{})
	in2.take(t, "\x1b[I")
	prefix(tea.KeyMsg{Type: tea.KeyLeft})
	in2.take(t, "\x1b[O")
	in1.take(t, "\x1b[I")

	prefix(digitKey("?"))
	in1.take(t, "\x1b[O")
	press(tea.KeyMsg{Type: tea.KeyEsc})
	in1.take(t, "\x1b[I")
	prefix(digitKey("0"))
	in1.take(t, "\x1b[O")
	prefix(digitKey("1"))
	in1.take(t, "\x1b[I")

	m.Update(tea.MouseMsg{X: 60, Y: 2, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	in1.take(t, "\x1b[O")
	in2.take(t, "\x1b[I")
	m.Update(tea.MouseMsg{X: 60, Y: 2, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	prefix(digitKey("z"))
	prefix(digitKey("z"))
	m.Update(tea.BlurMsg{})
	in2.take(t, "\x1b[O")
	m.Update(tea.FocusMsg{})
	in2.take(t, "\x1b[I")

	m.Update(applyMsg(func(*model) tea.Cmd {
		tb.remove(p2)
		tb.focus = p1
		return nil
	}))
	in1.take(t, "\x1b[I")
	p2.scr.focus(true)
	in2.take(t, "\x1b[I")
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

	press(tea.KeyMsg{Type: tea.KeyCtrlB})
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

	press(tea.KeyMsg{Type: tea.KeyCtrlB})
	press(tea.KeyMsg{Type: tea.KeyPgUp}) // enters a page up
	if off := s.scrollPos().offset; off != 4 {
		t.Fatalf("prefix pgup: %d", off)
	}

	m.pfx = config.Prefix{Key: "ctrl+a", Byte: 0x01}
	press(runes("q"))
	press(tea.KeyMsg{Type: tea.KeyCtrlB}) // no longer the prefix: goes to ssh
	press(tea.KeyMsg{Type: tea.KeyCtrlA})
	press(tea.KeyMsg{Type: tea.KeyCtrlA}) // the prefix twice sends it
	press(tea.KeyMsg{Type: tea.KeyCtrlA})
	press(runes("b")) // as does the prefix and b, and и in the Russian layout
	press(tea.KeyMsg{Type: tea.KeyCtrlA})
	press(runes("и"))
	press(tea.KeyMsg{Type: tea.KeyCtrlA})
	press(runes("bc")) // typed quickly: the command b, then c to ssh
	in.take(t, "\x02\x01\x01\x01\x01c")
	if h := m.prefixHint(); h != "^A" {
		t.Fatalf("hint: %q", h)
	}
}

func TestScrollModeFastKeys(t *testing.T) {
	p := mkPane("web1", true, 0)
	defer p.scr.close()
	var in syncBuf
	p.scr.connect(&in)
	tb := &tab{root: &node{p: p}, focus: p}
	p.t = tb
	m := &model{tabs: []*tab{tb}, active: 1}
	_, _ = p.scr.Write([]byte(numbered(1, 45)))
	m.key(tea.KeyMsg{Type: tea.KeyCtrlB})
	m.key(digitKey("[kkk"))
	if pos := p.scr.scrollPos(); !pos.on || pos.offset != 3 {
		t.Fatalf("kkk: scroll %v, offset %d", pos.on, pos.offset)
	}
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("kqecho"), Paste: true})
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("kqecho"), Alt: true})
	if pos := p.scr.scrollPos(); !pos.on || pos.offset != 3 {
		t.Fatalf("paste or alt: scroll %v, offset %d", pos.on, pos.offset)
	}
	m.key(digitKey("qecho"))
	in.take(t, "echo")
	p.scr.setScroll(true)
	m.key(digitKey("ллйтекст"))
	in.take(t, "текст")

	p.done = true
	p.scr.setScroll(true)
	m.key(digitKey("qq"))
	if p.scr.scrollPos().on || m.tab() != tb {
		t.Fatal("leaving scroll mode should keep the exited pane open")
	}
}

func TestPanePassthrough(t *testing.T) {
	p1, p2 := mkPane("web1", false, 0), mkPane("web2", false, 0)
	defer p1.scr.close()
	defer p2.scr.close()
	var in1, in2 syncBuf
	p1.scr.connect(&in1)
	p2.scr.connect(&in2)
	tb := &tab{name: "web1", num: 1, root: &node{p: p1}, focus: p1}
	p1.t = tb
	tb.split(p1, p2, true)
	m := &model{w: 120, h: 6, tabs: []*tab{tb}, active: 1}
	press := func(k tea.KeyType) { m.key(tea.KeyMsg{Type: k}) }
	click := func(x int) {
		m.update(tea.MouseMsg{X: x, Y: 2, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
		m.update(tea.MouseMsg{X: x, Y: 2, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	}

	p1.scr.setScroll(true)
	press(tea.KeyCtrlB)
	press(tea.KeyF12)
	if !p1.passthrough || p2.passthrough || m.status != "passthrough on: F12 back" {
		t.Fatalf("flags %v %v, status %q", p1.passthrough, p2.passthrough, m.status)
	}
	if p1.scr.scrollPos().on {
		t.Fatal("enabling passthrough did not leave scroll mode")
	}
	press(tea.KeyCtrlB)
	in1.take(t, "\x02")
	if m.prefix {
		t.Fatal("prefix armed in passthrough")
	}

	click(90)
	if tb.focus != p2 {
		t.Fatal("mouse did not focus the other pane")
	}
	press(tea.KeyCtrlB)
	if !m.prefix {
		t.Fatal("other pane did not handle prefix normally")
	}
	press(tea.KeyCtrlB)
	in2.take(t, "\x02")
	click(10)
	if tb.focus != p1 {
		t.Fatal("mouse did not return focus to the first pane")
	}
	p1.sync, p2.sync = true, true
	p1.scr.setScroll(true) // the mouse can re-enter scroll mode
	press(tea.KeyCtrlB)
	in1.take(t, "\x02")
	in2.take(t, "\x02")
	press(tea.KeyF12)
	if p1.passthrough || m.status != "passthrough off" {
		t.Fatalf("flag %v, status %q", p1.passthrough, m.status)
	}
	p1.scr.setScroll(false)
	press(tea.KeyCtrlB)
	if !m.prefix {
		t.Fatal("prefix did not return after F12")
	}
	press(tea.KeyCtrlB)
	in1.take(t, "\x02")
	in2.take(t, "\x02")
}

func TestExitedPaneIgnoresPassthrough(t *testing.T) {
	setup(t, "lab")
	p := mkPane("web1", false, 0)
	p.done, p.passthrough = true, true
	p.gone = make(chan struct{})
	tb := &tab{name: "web1", num: 1, root: &node{p: p}, focus: p}
	p.t = tb
	m := &model{w: 120, tabs: []*tab{tb}, active: 1, conn: &connecting{}}
	var in syncBuf
	p.scr.connect(&in)
	m.key(digitKey("r")) // reconnect is blocked by the existing login
	if m.prefix || !p.passthrough {
		t.Fatal("exited pane handled reconnect as passthrough")
	}
	m.key(tea.KeyMsg{Type: tea.KeyCtrlB})
	m.key(digitKey("m"))
	if m.active != 0 {
		t.Fatal("exited pane did not handle the prefix")
	}
	m.switchTab(1)
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.tabs) != 0 {
		t.Fatal("enter did not close the exited pane")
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
		if got := s.scrollPos(); got.on != on || on && got.offset != want {
			t.Fatalf("scroll %v %d, want %v %d", got.on, got.offset, on, want)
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

	_, _ = s.Write([]byte("\x1b[?1049l\x1b[?1000h\x1b[?1006h"))
	m.Update(tea.MouseMsg{X: 1, Y: 2, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress, Alt: true})
	pos(3, true)
	wheel(tea.MouseButtonWheelDown, 2)
	pos(0, false)
	s.send("!")
	in.take(t, "!")
}

func TestMouseForwarding(t *testing.T) {
	got := stubCopy(t)
	s := newScreen(9, 5)
	defer s.close()
	other := newScreen(10, 5)
	defer other.close()
	var in, otherIn syncBuf
	s.connect(&in)
	other.connect(&otherIn)
	p, q := &pane{scr: s}, &pane{scr: other}
	tb := &tab{root: &node{p: q}, focus: q}
	tb.split(q, p, true)
	m := &model{w: 20, h: 6, tabs: []*tab{tb}, active: 1}
	_, _ = s.Write([]byte("hello\x1b[?1000h\x1b[?1006h"))
	_, _ = other.Write([]byte("\x1b[?1000h\x1b[?1006h"))
	event := func(action tea.MouseAction, button tea.MouseButton, x, y int, alt bool) tea.Cmd {
		_, cmd := m.Update(tea.MouseMsg{Action: action, Button: button, X: x, Y: y, Alt: alt})
		return cmd
	}
	event(tea.MouseActionPress, tea.MouseButtonLeft, 12, 2, false)
	if tb.focus != p || m.drag != nil || s.hasSel() {
		t.Fatal("remote press did not focus the pane or started a selection")
	}
	event(tea.MouseActionRelease, tea.MouseButtonLeft, 12, 2, false)
	in.take(t, "\x1b[<0;2;2M\x1b[<0;2;2m")
	event(tea.MouseActionPress, tea.MouseButtonWheelUp, 13, 3, false)
	in.take(t, "\x1b[<64;3;3M")
	event(tea.MouseActionMotion, tea.MouseButtonNone, 13, 3, false)
	s.send("!")
	in.take(t, "!")

	// A release over the tab bar belongs to the pane, not the tab bar.
	event(tea.MouseActionPress, tea.MouseButtonLeft, 12, 2, false)
	event(tea.MouseActionRelease, tea.MouseButtonNone, 0, 0, false)
	in.take(t, "\x1b[<0;2;2M\x1b[<0;1;1m")
	if m.active != 1 {
		t.Fatal("release switched tabs")
	}

	// A local selection stays local even if Alt is released during the drag.
	event(tea.MouseActionPress, tea.MouseButtonLeft, 11, 1, true)
	event(tea.MouseActionMotion, tea.MouseButtonLeft, 14, 1, false)
	run(m, event(tea.MouseActionRelease, tea.MouseButtonLeft, 14, 1, false))
	if *got != "hell" {
		t.Fatalf("alt drag copied %q", *got)
	}
	s.send("!")
	in.take(t, "!")

	s.setScroll(true)
	event(tea.MouseActionPress, tea.MouseButtonLeft, 16, 1, false)
	if m.drag != p {
		t.Fatal("scroll mode did not start a local selection")
	}
	event(tea.MouseActionRelease, tea.MouseButtonLeft, 16, 1, false)
	s.setScroll(false)

	_, _ = s.Write([]byte("\x1b[?1000l\x1b[?1002h"))
	event(tea.MouseActionPress, tea.MouseButtonLeft, 12, 2, false)
	event(tea.MouseActionMotion, tea.MouseButtonLeft, 1, 20, false)
	event(tea.MouseActionRelease, tea.MouseButtonLeft, 1, 20, false)
	in.take(t, "\x1b[<0;2;2M\x1b[<32;1;5M\x1b[<0;1;5m")
	other.send("!")
	otherIn.take(t, "!")

	_, _ = s.Write([]byte("\x1b[?1002l\x1b[?1003h"))
	_, _ = m.Update(tea.MouseMsg{Action: tea.MouseActionMotion, Button: tea.MouseButtonNone, X: 13, Y: 3, Shift: true, Ctrl: true})
	in.take(t, "\x1b[<55;3;3M")
	m.ov = &text{ttl: "keys"}
	event(tea.MouseActionPress, tea.MouseButtonLeft, 12, 2, false)
	event(tea.MouseActionRelease, tea.MouseButtonLeft, 12, 2, false)
	s.send("!")
	in.take(t, "!")
}

func TestMouseTrackingModes(t *testing.T) {
	s := newScreen(20, 5)
	defer s.close()
	var in syncBuf
	s.connect(&in)
	motion := tea.MouseMsg{Action: tea.MouseActionMotion, Button: tea.MouseButtonNone, Shift: true, Ctrl: true}
	for _, mode := range []string{"9", "1000", "1002", "1003"} {
		_, _ = s.Write([]byte("\x1b[?" + mode + "h\x1b[?1006h"))
		if !s.mouseOn() {
			t.Fatalf("mode %s was not enabled", mode)
		}
		s.sendMouse(motion, 2, 1)
		if mode == "1003" {
			in.take(t, "\x1b[<55;3;2M")
		} else {
			s.send("!")
			in.take(t, "!")
		}
		_, _ = s.Write([]byte("\x1b[?" + mode + "l"))
		if s.mouseOn() {
			t.Fatalf("mode %s was not disabled", mode)
		}
	}
	_, _ = s.Write([]byte("\x1b[?1000h\x1b[?1002h\x1b[?1000l"))
	if !s.mouseOn() {
		t.Fatal("disabling one mode cleared another")
	}
	_, _ = s.Write([]byte("\x1bc"))
	if s.mouseOn() {
		t.Fatal("terminal reset left mouse tracking enabled")
	}
	_, _ = s.Write([]byte("\x1b[?1000h"))
	s.sendMouse(tea.MouseMsg{Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft}, 2, 1)
	in.take(t, "\x1b[M#\x23\x22")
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

	m.switchTab(1)
	p1.scr.selLine(0)
	mouse(tea.MouseActionPress, m.w-2, 5)
	if t1.focus != p2 || m.drag != p2 || p1.scr.hasSel() {
		t.Fatalf("pane press: focus %v, drag %v, old selection %v", t1.focus == p2, m.drag == p2, p1.scr.hasSel())
	}
}

func stubCopy(t *testing.T) *string {
	var got string
	old := copyText
	copyText = func(s string) error { got = s; return nil }
	t.Cleanup(func() { copyText = old })
	return &got
}

// run runs cmd and gives its message to m, returning the next command.
func run(m *model, cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	_, next := m.Update(cmd())
	return next
}

func TestRemoteOSC52(t *testing.T) {
	setup(t, "lab")
	got := stubCopy(t)
	m := New(Options{Tenant: "lab"}).(*model)
	p := mkPane("web1", true, 0)
	defer p.scr.close()
	p.gone = make(chan struct{})
	p.st.tried = true
	tb := &tab{root: &node{p: p}, focus: p}
	p.t = tb
	m.tabs, m.active = []*tab{tb}, 1

	copyOutput := func(seq string) {
		t.Helper()
		_, _ = p.scr.Write([]byte(seq))
		_, cmd := m.Update(p.watch()())
		msg := cmd()
		batch, ok := msg.(tea.BatchMsg)
		if !ok || len(batch) != 2 {
			t.Fatalf("expected watch and copy commands, got %T", msg)
		}
		run(m, batch[1])
	}
	for _, end := range []string{"\a", "\x1b\\"} {
		*got = ""
		copyOutput("\x1b]52;c;aGVsbG8=" + end)
		if *got != "hello" || m.status != "copied 5 characters from web1" {
			t.Fatalf("copied %q, status %q", *got, m.status)
		}
	}
	copyOutput("\x1b]52;ps;5pel5pys\a")
	if *got != "日本" || m.status != "copied 2 characters from web1" {
		t.Fatalf("unicode copy %q, status %q", *got, m.status)
	}
	copyOutput("\x1b]52;c;YQ=\a")
	if *got != "a" {
		t.Fatalf("partial padding: %q", *got)
	}
	large := strings.Repeat("a", 1<<20)
	copyOutput("\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(large)) + "\a")
	if *got != large || m.status != "copied 1048576 characters from web1" {
		t.Fatalf("maximum copy: %d bytes, status %q", len(*got), m.status)
	}

	for _, payload := range []string{"c;?", "c;", "c;%%%", "x;aGVsbG8=", "c;YQ===", "c;" + base64.StdEncoding.EncodeToString(make([]byte, (1<<20)+1))} {
		*got = ""
		_, _ = p.scr.Write([]byte("\x1b]52;" + payload + "\a"))
		if p.scr.clipboard != "" {
			t.Fatalf("accepted invalid OSC 52: %.20q", payload)
		}
		_, _ = m.Update(p.watch()())
	}
	select {
	case b := <-p.scr.q:
		t.Fatalf("answered a clipboard query: %q", b)
	default:
	}
	_, _ = p.scr.Write([]byte("\x1b]52;;Zmlyc3Q\a\x1b]52;7;c2Vjb25k\a"))
	_, cmd := m.Update(p.watch()())
	batch := cmd().(tea.BatchMsg)
	run(m, batch[1])
	if *got != "second" {
		t.Fatalf("latest copy: %q", *got)
	}

	if err := os.WriteFile(paths.GlobalConfig(), []byte("osc52: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	disabled := New(Options{Tenant: "lab"}).(*model)
	disabled.tabs, disabled.active = []*tab{tb}, 1
	p.scr.osc52 = !disabled.noOSC52
	*got = ""
	_, _ = p.scr.Write([]byte("\x1b]52;c;aGVsbG8=\a"))
	if cmd := disabled.copyRemote(p); cmd != nil {
		t.Fatal("disabled OSC 52 produced a copy command")
	}
	_, _ = disabled.Update(p.watch()())
	if *got != "" || disabled.status != "" || p.scr.clipboard != "" {
		t.Fatalf("disabled: copied %q, status %q", *got, disabled.status)
	}
}

func TestHiddenOutput(t *testing.T) {
	setup(t, "lab")
	got := stubCopy(t)
	m := New(Options{Tenant: "lab"}).(*model)
	newPane := func(label string) *pane {
		p := mkPane(label, true, 0)
		t.Cleanup(p.scr.close)
		p.gone, p.shown = make(chan struct{}), make(chan struct{}, 1)
		p.t = &tab{root: &node{p: p}, focus: p}
		return p
	}
	shown, hidden := newPane("web1"), newPane("web2")
	m.tabs, m.active = []*tab{shown.t, hidden.t}, 1

	for _, newerFirst := range []bool{true, false} {
		*got = ""
		_, _ = hidden.scr.Write([]byte("\x1b]52;c;b2xk\a"))
		_, _ = shown.scr.Write([]byte("\x1b]52;c;bmV3\a"))
		older, newer := m.copyRemote(hidden), m.copyRemote(shown)
		if newerFirst {
			run(m, newer)
			run(m, older)
		} else {
			run(m, older)
			run(m, newer)
		}
		if *got != "new" {
			t.Fatalf("newer first %v: clipboard %q, want the newer copy", newerFirst, *got)
		}
	}

	_, _ = hidden.scr.Write([]byte("x"))
	done := make(chan tea.Msg)
	go func() { done <- hidden.watchAfter(time.Hour)() }()
	m.switchTab(2)
	select {
	case msg := <-done:
		if msg != (paneOutputMsg{hidden}) {
			t.Fatalf("got %v", msg)
		}
	case <-time.After(waitLimit):
		t.Fatal("showing the tab did not end the wait")
	}
}

func TestSelectDrag(t *testing.T) {
	got := stubCopy(t)
	s := newScreen(20, 5)
	defer s.close()
	var in syncBuf
	s.connect(&in)
	p := &pane{scr: s}
	tb := &tab{root: &node{p: p}, focus: p}
	p.t = tb
	m := &model{w: 20, h: 6, tabs: []*tab{tb}, active: 1}
	_, _ = s.Write([]byte(numbered(1, 30))) // 25 lines of history
	mouse := func(a tea.MouseAction, x, y int) tea.Cmd {
		_, cmd := m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: a})
		return cmd
	}
	pos := func(want int, on bool) {
		t.Helper()
		if got := s.scrollPos(); got.on != on || on && got.offset != want {
			t.Fatalf("scroll %v %d, want %v %d", got.on, got.offset, on, want)
		}
	}

	if mouse(tea.MouseActionPress, 2, 2) != nil || mouse(tea.MouseActionRelease, 2, 2) != nil || s.hasSel() {
		t.Fatal("a click selected or copied")
	}

	mouse(tea.MouseActionPress, 0, 3) // "28"
	tick := mouse(tea.MouseActionMotion, 1, 0)
	pos(1, true)
	if tick == nil || mouse(tea.MouseActionMotion, 1, 0) != nil {
		t.Fatal("scrolling above the pane needs one tick")
	}
	pos(2, true)
	gen := m.tickGen
	if tick = run(m, tick); tick == nil {
		t.Fatal("the tick did not go on")
	}
	pos(3, true)
	mouse(tea.MouseActionMotion, 0, 2) // back inside: "24"
	if run(m, tick) != nil {
		t.Fatal("ticks go on with the pointer inside")
	}
	pos(3, true)
	if run(m, mouse(tea.MouseActionRelease, 0, 2)); *got != "24\n25\n26\n27\n2" || m.status != "copied 13 characters" {
		t.Fatalf("copied %q, status %q", *got, m.status)
	}
	if l := s.lines(false); s.hasSel() || strings.Contains(l[1], "7m") {
		t.Fatalf("the release kept the highlight: %q", l)
	}
	if _, cmd := m.Update(dragTickMsg{gen}); cmd != nil {
		t.Fatal("a tick after the release scrolled")
	}

	_, _ = s.Write([]byte("\r\n31"))
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")}) // a scroll key
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	in.take(t, "x")

	s.setScroll(true)
	s.scrollBy(2)
	mouse(tea.MouseActionPress, 0, 1)
	mouse(tea.MouseActionMotion, 4, 6) // below the pane
	pos(1, true)
	mouse(tea.MouseActionMotion, 4, 7)
	pos(0, false) // the bottom leaves the scroll mode
	run(m, mouse(tea.MouseActionRelease, 4, 7))
	if *got != "25\n26\n27\n28\n29\n30\n31" {
		t.Fatalf("drag down copied %q", *got)
	}

	m.ov = &text{ttl: "keys"}
	if mouse(tea.MouseActionPress, 0, 1); m.drag != nil {
		t.Fatal("a press through an overlay started a selection")
	}
}

func TestSelectClicks(t *testing.T) {
	got := stubCopy(t)
	s := newScreen(20, 5)
	defer s.close()
	s.connect(&syncBuf{})
	p := &pane{scr: s}
	tb := &tab{root: &node{p: p}, focus: p}
	p.t = tb
	m := &model{w: 20, h: 6, tabs: []*tab{tb}, active: 1}
	_, _ = s.Write([]byte("hello world  \r\nnext"))
	click := func(x, y int) tea.Cmd {
		_, cmd := m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
		_, c2 := m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
		if c2 != nil {
			t.Fatal("the release of a click copied")
		}
		return cmd
	}

	if run(m, click(8, 1)) != nil || *got != "" {
		t.Fatal("one click copied")
	}
	run(m, click(8, 1))
	if *got != "world" || m.status != "copied 5 characters" || s.hasSel() {
		t.Fatalf("double click copied %q, highlight kept %v", *got, s.hasSel())
	}
	run(m, click(8, 1))
	if *got != "hello world" {
		t.Fatalf("triple click copied %q", *got)
	}
	if click(8, 1); s.hasSel() {
		t.Fatal("a fourth click kept the line")
	}
	click(2, 2)
	if run(m, click(2, 2)); *got != "next" {
		t.Fatalf("double click on another cell: %q", *got)
	}
	click(1, 1)
	if click(2, 1); s.hasSel() {
		t.Fatal("clicks on two cells made a double click")
	}
}

// runAll runs cmd and its batches, giving every message to m.
func runAll(m *model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			runAll(m, c)
		}
	case dragTickMsg:
	default:
		m.Update(msg)
	}
}

// TestSelectEdges covers a pane ending at the bottom of the terminal, whose
// last row scrolls a drag down, a lost release, and the scroll label next
// to the status.
func TestSelectEdges(t *testing.T) {
	got := stubCopy(t)
	s := newScreen(20, 5)
	defer s.close()
	s.connect(&syncBuf{})
	p := &pane{scr: s}
	tb := &tab{root: &node{p: p}, focus: p}
	p.t = tb
	m := &model{w: 40, h: 6, tabs: []*tab{tb}, active: 1}
	_, _ = s.Write([]byte(numbered(1, 30)))
	mouse := func(a tea.MouseAction, x, y int) tea.Cmd {
		_, cmd := m.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: a})
		return cmd
	}

	s.setScroll(true)
	s.scrollBy(3)
	mouse(tea.MouseActionPress, 0, 2)
	if mouse(tea.MouseActionMotion, 1, 5) == nil { // the last row of the terminal
		t.Fatal("the last row did not start scrolling down")
	}
	if off := s.scrollPos().offset; off != 2 {
		t.Fatalf("offset %d, want 2", off)
	}
	runAll(m, mouse(tea.MouseActionRelease, 1, 5))
	if *got != "24\n25\n26\n27\n28" {
		t.Fatalf("copied %q", *got)
	}
	if r := ansi.Strip(m.barRight()); !strings.Contains(r, "scroll") || !strings.Contains(r, "copied") {
		t.Fatalf("bar right %q", r)
	}
	if bar := ansi.Strip(m.tabBar()); !strings.Contains(bar, "copied") || len([]rune(bar)) != m.w {
		t.Fatalf("tab bar %q", bar)
	}

	*got = ""
	mouse(tea.MouseActionPress, 0, 1)
	mouse(tea.MouseActionMotion, 1, 2) // released over tmux's status line: no report
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	runAll(m, cmd)
	if *got == "" || m.drag != nil {
		t.Fatalf("a key after a lost release: copied %q, drag %v", *got, m.drag != nil)
	}
	*got = ""
	mouse(tea.MouseActionPress, 3, 1) // not a double click on the cell above
	mouse(tea.MouseActionMotion, 1, 2)
	runAll(m, mouse(tea.MouseActionPress, 5, 3))
	if *got == "" {
		t.Fatal("a press after a lost release copied nothing")
	}
	runAll(m, mouse(tea.MouseActionRelease, 5, 3))
	*got = ""
	mouse(tea.MouseActionPress, 7, 1)
	mouse(tea.MouseActionMotion, 1, 2)
	_, cmd = m.Update(tea.MouseMsg{X: 1, Y: 2, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	if runAll(m, cmd); *got == "" {
		t.Fatal("the wheel after a lost release copied nothing")
	}
}

// TestBorders: panes are parted by tmux-like borders, joined where they meet;
// no title lines.
func TestBorders(t *testing.T) {
	m := &model{w: 11, h: 6} // 11×5 below the tab bar
	ps := []*pane{{scr: newScreen(1, 1)}, {scr: newScreen(1, 1)}, {scr: newScreen(1, 1)}}
	for _, p := range ps {
		defer p.scr.close()
	}
	tb := &tab{root: &node{p: ps[0]}, focus: ps[0]}
	tb.split(ps[0], ps[1], true)
	tb.split(ps[1], ps[2], false)
	for p, c := range m.areas(tb) {
		p.scr.resize(c.w, c.h)
	}
	var got []string
	for _, l := range m.render(tb) {
		got = append(got, ansi.Strip(l))
	}
	want := []string{
		"     │     ",
		"     │     ",
		"     ├─────",
		"     │     ",
		"     │     ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("borders:\n%s", strings.Join(got, "\n"))
	}
	if c := m.areas(tb)[ps[2]]; c != (rect{6, 3, 5, 2}) {
		t.Fatalf("lower right pane: %v", c)
	}
}

// TestResizeKeys: prefix ctrl+arrow moves a border of the focused pane a
// cell, alt+arrow and H J K L five, and more resize keys right after need no
// prefix.
func TestResizeKeys(t *testing.T) {
	m := &model{w: 81, h: 22} // panes get 81×21 below the tab bar
	ps := []*pane{{scr: newScreen(1, 1), done: true}, {scr: newScreen(1, 1), done: true}, {scr: newScreen(1, 1), done: true}}
	for _, p := range ps {
		defer p.scr.close()
	}
	p1, p2, p3 := ps[0], ps[1], ps[2]
	tb := &tab{root: &node{p: p1}, focus: p1}
	tb.split(p1, p2, true)
	tb.split(p2, p3, false)
	m.tabs, m.active = []*tab{tb}, 1
	area := func(p *pane) rect { return m.areas(tb)[p] }
	ctrl := map[string]tea.KeyType{"left": tea.KeyCtrlLeft, "right": tea.KeyCtrlRight, "up": tea.KeyCtrlUp, "down": tea.KeyCtrlDown}

	m.prefixCmd(tea.KeyMsg{Type: ctrl["right"]})
	if a := area(p1); a.w != 41 || area(p2).x != 42 {
		t.Fatalf("ctrl+right: %v %v", a, area(p2))
	}
	if w, _ := p1.scr.size(); w != 41 {
		t.Fatalf("pane not resized: %d", w)
	}
	m.prefixCmd(digitKey("H"))
	if a := area(p1); a.w != 36 {
		t.Fatalf("H: %v", a)
	}
	m.prefixCmd(tea.KeyMsg{Type: tea.KeyLeft, Alt: true})
	if a := area(p1); a.w != 31 {
		t.Fatalf("alt+left: %v", a)
	}
	m.prefixCmd(tea.KeyMsg{Type: ctrl["up"]}) // p1 has no split above or below
	if a := area(p1); a != (rect{0, 0, 31, 21}) {
		t.Fatalf("ctrl+up on p1: %v", a)
	}

	// p3 below p2: up grows p3, left moves the border of p1 and p2|p3
	tb.focus = p3
	m.prefixCmd(tea.KeyMsg{Type: ctrl["up"]})
	if a := area(p3); a.y != 10 || a.h != 11 || area(p2).h != 9 {
		t.Fatalf("ctrl+up on p3: %v %v", a, area(p2))
	}
	m.prefixCmd(digitKey("L"))
	if a := area(p1); a.w != 36 {
		t.Fatalf("L on p3: %v", a)
	}

	// a border stops a cell from the edge
	for range 20 {
		m.prefixCmd(tea.KeyMsg{Type: ctrl["down"]})
	}
	if a := area(p3); a.h != 1 || a.y != 20 {
		t.Fatalf("ctrl+down at the edge: %v", a)
	}

	// repeat: the next resize key within resizeRepeat needs no prefix; any
	// other key ends it
	m.key(tea.KeyMsg{Type: tea.KeyCtrlB})
	m.key(digitKey("K"))
	m.key(digitKey("K"))
	if a := area(p3); a.h != 11 {
		t.Fatalf("repeat: %v", a)
	}
	m.repeatTill = time.Now().Add(-time.Millisecond)
	m.key(digitKey("K"))
	if a := area(p3); a.h != 11 || m.prefix {
		t.Fatalf("repeat over: %v", a)
	}

	// zoom ends; one pane has nothing to resize
	tb.zoom = true
	m.prefixCmd(digitKey("J"))
	if tb.zoom || area(p3).h != 6 {
		t.Fatalf("resize while zoomed: %v %v", tb.zoom, area(p3))
	}
	tb.remove(p2)
	tb.remove(p3)
	m.prefixCmd(digitKey("H"))
	if !strings.Contains(m.status, "resizing needs a split") {
		t.Fatalf("one pane: %q", m.status)
	}
}

// TestDragBorder: a left drag from a border between panes moves it,
// keeping a cell on either side, and sends nothing to the panes.
func TestDragBorder(t *testing.T) {
	m := &model{w: 81, h: 22}
	ps := []*pane{{scr: newScreen(1, 1), done: true}, {scr: newScreen(1, 1), done: true}, {scr: newScreen(1, 1), done: true}}
	for _, p := range ps {
		defer p.scr.close()
	}
	p1, p2, p3 := ps[0], ps[1], ps[2]
	tb := &tab{root: &node{p: p1}, focus: p1}
	tb.split(p1, p2, true)
	tb.split(p2, p3, false)
	m.tabs, m.active = []*tab{tb}, 1
	area := func(p *pane) rect { return m.areas(tb)[p] }
	mouse := func(a tea.MouseAction, x, y int) {
		b := tea.MouseButtonLeft
		if a == tea.MouseActionRelease {
			b = tea.MouseButtonNone
		}
		m.Update(tea.MouseMsg{X: x, Y: y, Button: b, Action: a})
	}

	mouse(tea.MouseActionPress, 40, 5) // the border of p1 and p2|p3
	if m.border == nil || tb.focus != p1 {
		t.Fatal("press on a border starts no border drag")
	}
	mouse(tea.MouseActionMotion, 30, 7)
	if a := area(p1); a.w != 30 || area(p2).x != 31 {
		t.Fatalf("drag left: %v %v", a, area(p2))
	}
	mouse(tea.MouseActionMotion, 100, 7)
	if a := area(p2); a.w != 1 || a.x != 80 {
		t.Fatalf("drag past the edge: %v", a)
	}
	mouse(tea.MouseActionRelease, 50, 7)
	if m.border != nil || area(p1).w != 50 {
		t.Fatalf("release: %v %v", m.border, area(p1))
	}
	mouse(tea.MouseActionMotion, 20, 7) // no button held: nothing moves
	if area(p1).w != 50 {
		t.Fatal("motion after the release moved the border")
	}

	// the border between p2 and p3 (row 11 below the tab bar: y 11)
	mouse(tea.MouseActionPress, 60, 11)
	mouse(tea.MouseActionMotion, 60, 6)
	mouse(tea.MouseActionRelease, 60, 6)
	if a := area(p2); a.h != 5 || area(p3).y != 6 {
		t.Fatalf("drag up: %v %v", a, area(p3))
	}

	// a press inside a pane is no border drag; zoomed, no border is shown
	mouse(tea.MouseActionPress, 10, 5)
	mouse(tea.MouseActionRelease, 10, 5)
	if m.border != nil || tb.focus != p1 {
		t.Fatal("press in a pane")
	}
	tb.zoom = true
	mouse(tea.MouseActionPress, 50, 5)
	if m.border != nil {
		t.Fatal("border drag while zoomed")
	}
}

// TestResizeEdges: a border leaves the panes of a nested split a cell each,
// letters typed quickly as one key all resize, and a click ends the repeat.
func TestResizeEdges(t *testing.T) {
	m := &model{w: 81, h: 22}
	ps := []*pane{{scr: newScreen(1, 1), done: true}, {scr: newScreen(1, 1), done: true}, {scr: newScreen(1, 1), done: true}}
	for _, p := range ps {
		defer p.scr.close()
	}
	p1, p2, p3 := ps[0], ps[1], ps[2]
	tb := &tab{root: &node{p: p1}, focus: p1}
	tb.split(p1, p2, true)
	tb.split(p2, p3, true) // p1 | p2 | p3
	m.tabs, m.active = []*tab{tb}, 1
	area := func(p *pane) rect { return m.areas(tb)[p] }

	for range 20 {
		m.prefixCmd(digitKey("L"))
	}
	if area(p1).w != 77 || area(p2) != (rect{78, 0, 1, 21}) || area(p3) != (rect{80, 0, 1, 21}) {
		t.Fatalf("nested split squeezed: %v %v %v", area(p1), area(p2), area(p3))
	}

	m.repeatTill = time.Time{}
	m.key(tea.KeyMsg{Type: tea.KeyCtrlB})
	m.key(digitKey("HH"))
	if area(p1).w != 67 || m.prefix {
		t.Fatalf("prefix HH: %v", area(p1))
	}
	m.key(digitKey("HHH"))
	if area(p1).w != 52 {
		t.Fatalf("repeat HHH: %v", area(p1))
	}

	// HHx: two resizes, then x as a key of its own (a prefix x would ask to
	// close the pane)
	m.key(digitKey("HHx"))
	if area(p1).w != 42 || m.ov != nil || !m.repeatTill.IsZero() {
		t.Fatalf("repeat HHx: %v %v", area(p1), m.ov)
	}
	// a resize with no split that way still starts the repeat
	m.key(tea.KeyMsg{Type: tea.KeyCtrlB})
	m.key(tea.KeyMsg{Type: tea.KeyCtrlUp})
	m.key(digitKey("H"))
	if area(p1).w != 37 {
		t.Fatalf("repeat after ctrl+up: %v", area(p1))
	}

	x := area(p2).x + 1
	m.Update(tea.MouseMsg{X: x, Y: 5, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	m.Update(tea.MouseMsg{X: x, Y: 5, Action: tea.MouseActionRelease})
	if !m.repeatTill.IsZero() || tb.focus != p2 {
		t.Fatal("a click keeps the repeat")
	}
}

// TestDragBorderLost: a drag of a border ends on a key or a wheel event (its
// release was lost), and moves nothing once a closed pane changed its split.
func TestDragBorderLost(t *testing.T) {
	m := &model{w: 81, h: 22}
	ps := []*pane{{scr: newScreen(1, 1), done: true}, {scr: newScreen(1, 1), done: true}, {scr: newScreen(1, 1), done: true}}
	for _, p := range ps {
		defer p.scr.close()
	}
	p1, p2, p3 := ps[0], ps[1], ps[2]
	tb := &tab{root: &node{p: p1}, focus: p1}
	tb.split(p1, p2, true)
	tb.split(p2, p3, false)
	m.tabs, m.active = []*tab{tb}, 1
	area := func(p *pane) rect { return m.areas(tb)[p] }
	press := func() {
		m.Update(tea.MouseMsg{X: 40, Y: 5, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
		if m.border == nil {
			t.Fatal("no border drag")
		}
	}

	press()
	m.Update(tea.MouseMsg{X: 40, Y: 5, Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	if m.border != nil {
		t.Fatal("wheel keeps the border drag")
	}
	press()
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlB})
	if m.border != nil {
		t.Fatal("a key keeps the border drag")
	}
	m.prefix = false

	press()
	tb.remove(p1) // the split of p1 and p2|p3 becomes the one of p2 and p3
	m.Update(tea.MouseMsg{X: 40, Y: 15, Button: tea.MouseButtonLeft, Action: tea.MouseActionMotion})
	if a := area(p2); a != (rect{0, 0, 81, 10}) {
		t.Fatalf("drag moved the split of p2 and p3: %v", a)
	}
}

// TestLayoutLeast: a split whose ratio would squeeze a nested split below a
// cell per pane gives that split room, as long as the area has it.
func TestLayoutLeast(t *testing.T) {
	ps := []*pane{{}, {}, {}, {}}
	inner := &node{wide: true, ratio: 0.9, a: &node{p: ps[2]}, b: &node{p: ps[3]}}
	mid := &node{wide: true, ratio: 0.9, a: &node{p: ps[1]}, b: inner}
	root := &node{wide: true, ratio: 0.9, a: &node{p: ps[0]}, b: mid}
	out := map[*pane]rect{}
	root.layout(rect{0, 0, 20, 5}, out, nil)
	want := []rect{{0, 0, 14, 5}, {15, 0, 1, 5}, {17, 0, 1, 5}, {19, 0, 1, 5}}
	for i, p := range ps {
		if out[p] != want[i] {
			t.Fatalf("pane %d: %v, want %v", i+1, out[p], want[i])
		}
	}
}

func BenchmarkRenderSplit(b *testing.B) {
	for _, w := range []int{80, 240} {
		b.Run(fmt.Sprintf("%d", w), func(b *testing.B) {
			m := &model{w: w, h: 25}
			top, bottom := &pane{}, &pane{}
			tb := &tab{root: &node{p: top}, focus: top}
			tb.split(top, bottom, false)
			for p, r := range m.areas(tb) {
				p.scr = newScreen(r.w, r.h)
				defer p.scr.close()
				_, _ = p.scr.Write([]byte("ready"))
			}
			b.ReportAllocs()
			for b.Loop() {
				m.render(tb)
			}
		})
	}
}

func TestExitBannerKeepsLastRow(t *testing.T) {
	for _, suffix := range []string{"", "\x1b[H"} {
		p := mkPane("web1", true, 3)
		t.Cleanup(p.scr.close)
		p.scr.resize(70, 10)
		_, _ = p.scr.Write([]byte("1\r\n2\r\n3\r\n4\r\n5\r\n6\r\n7\r\n8\r\n9\r\nEND" + suffix))
		p.done = true
		tb := &tab{root: &node{p: p}, focus: p}
		p.t = tb
		m := &model{w: 70, h: 11, active: 1, tabs: []*tab{tb}}
		check := func(first, last string) {
			t.Helper()
			lines := m.render(tb)
			if len(lines) != 10 || strings.TrimSpace(ansi.Strip(lines[0])) != first ||
				strings.TrimSpace(ansi.Strip(lines[8])) != last || !strings.Contains(ansi.Strip(lines[9]), "exit 3") {
				t.Fatalf("pane: %q", lines)
			}
		}
		check("2", "END")
		p.scr.setScroll(true)
		check("2", "END")
		p.scrollKey(digitKey("k"))
		check("1", "9")
		p.scrollKey(digitKey("G"))
		check("2", "END")
		m.selectAt(p, 0, 9)
		p.scr.selTo(8, 2)
		if got := p.scr.selText(); got != "END" {
			t.Fatalf("selected %q", got)
		}
		m.stopDrag()
		m.selectAt(p, 0, 10)
		if m.drag != nil {
			t.Fatal("started a selection on the exit banner")
		}
		p.scr.setScroll(false)
		sized(m, 70, 2)
		if got := ansi.Strip(m.render(tb)[0]); !strings.Contains(got, "exit 3") {
			t.Fatalf("one-row status: %q", got)
		}
		p.scr.setScroll(true)
		if got := strings.TrimSpace(ansi.Strip(m.render(tb)[0])); got != "END" {
			t.Fatalf("one-row scroll mode: %q", got)
		}
	}
}
