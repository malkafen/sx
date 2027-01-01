package tui

import (
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
)

func trackMouse(p *pane) *syncBuf {
	in := &syncBuf{}
	p.scr.connect(in)
	_, _ = p.scr.Write([]byte("hello\x1b[?1002h\x1b[?1006h"))
	return in
}

func TestPointerForwardedDrag(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, left, right := mousePanes(t)
		other, in := trackMouse(left), trackMouse(right)
		left.scr.selLine(0)
		right.scr.selLine(0)
		m.pointer(pointerReport(tea.MouseWheelMsg{X: 22, Y: 2, Button: tea.MouseWheelDown}))
		if m.tab().focus != left || m.mouseDrag != nil || !left.scr.hasSel() || !right.scr.hasSel() {
			t.Fatal("forwarded wheel changed focus, drag or selection")
		}
		synctest.Wait()
		in.take(t, "\x1b[<65;2;2M")

		m.mouseDrag, m.down = left, &point{1, 0}
		m.pointer(pointerReport(tea.MouseClickMsg{X: 22, Y: 2, Button: tea.MouseRight}))
		if m.tab().focus != right || m.mouseDrag != right || m.mouseButton != tea.MouseRight ||
			m.down != nil || m.drag != nil || left.scr.hasSel() || right.scr.hasSel() {
			t.Fatal("remote press did not take over the drag and clear selections")
		}
		m.pointer(pointerReport(tea.MouseMotionMsg{X: 0, Y: 0, Button: tea.MouseRight}))
		m.pointer(pointerReport(tea.MouseMotionMsg{X: 50, Y: 8, Button: tea.MouseRight}))
		m.pointer(pointerReport(tea.MouseReleaseMsg{X: 0, Y: 8, Button: tea.MouseNone}))
		if m.mouseDrag != nil || m.tab().focus != right {
			t.Fatal("release kept the drag or changed focus")
		}
		synctest.Wait()
		in.take(t, "\x1b[<2;2;2M\x1b[<34;1;1M\x1b[<34;20;5M\x1b[<2;1;5m")
		other.take(t, "")
	})
}

func TestPointerBlockedDrag(t *testing.T) {
	for _, block := range []string{"overlay", "alt", "scroll"} {
		t.Run(block, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, left, right := mousePanes(t)
				other, in := trackMouse(left), trackMouse(right)
				m.pointer(pointerReport(tea.MouseClickMsg{X: 21, Y: 1, Button: tea.MouseLeft}))
				switch block {
				case "overlay":
					m.ov = &text{}
				case "scroll":
					right.scr.setScroll(true)
				}
				e := pointerReport(tea.MouseMotionMsg{X: 2, Y: 2, Button: tea.MouseLeft, Mod: altMod(block == "alt")})
				m.pointer(e)
				if m.mouseDrag != right {
					t.Fatal("motion lost the pressed pane before release")
				}
				e.Action, e.Button = mouseRelease, tea.MouseNone
				m.pointer(e)
				if m.mouseDrag != nil || m.drag != nil || m.tab().focus != right {
					t.Fatal("blocked release kept a drag or moved focus")
				}
				synctest.Wait()
				in.take(t, "\x1b[<0;1;1M")
				other.take(t, "")
			})
		})
	}
}

func TestPointerAltSelection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, left, right := mousePanes(t)
		in := trackMouse(right)
		left.scr.selLine(0)
		m.pointer(pointerReport(tea.MouseClickMsg{X: 22, Y: 1, Button: tea.MouseLeft, Mod: tea.ModAlt}))
		if m.tab().focus != right || m.drag != right || m.mouseDrag != nil || left.scr.hasSel() {
			t.Fatal("Alt press did not start a local selection in the new pane")
		}
		m.pointer(pointerReport(tea.MouseMotionMsg{X: 24, Y: 1, Button: tea.MouseLeft}))
		if got := right.scr.selText(); got != "ell" {
			t.Fatalf("selected %q", got)
		}
		synctest.Wait()
		in.take(t, "")
	})
}

func TestCopySelEmpty(t *testing.T) {
	p := mkPane("example.com", true, 0)
	t.Cleanup(p.scr.close)
	if copySel(p) != nil {
		t.Error("copy command without a selection")
	}
	p.scr.selLine(0)
	if !p.scr.hasSel() || copySel(p) != nil {
		t.Error("expected a blank line selection without a copy command")
	}
}

func TestCopySelOutOfOrder(t *testing.T) {
	copied := stubCopy(t)
	p := mkPane("example.com", true, 0)
	t.Cleanup(p.scr.close)
	_, _ = p.scr.Write([]byte("first\r\nnext"))
	p.scr.selLine(0)
	first := copySel(p)
	p.scr.selLine(1)
	next := copySel(p)
	p.scr.selClear()
	if first == nil || next == nil {
		t.Fatal("missing copy command")
	}
	if msg := next(); msg != (copiedMsg{n: 4}) || *copied != "next" {
		t.Fatalf("newer copy: %v, clipboard %q", msg, *copied)
	}
	if msg := first(); msg != nil || *copied != "next" {
		t.Fatalf("older copy: %v, clipboard %q", msg, *copied)
	}
}

func TestPointerDoubleClickBlank(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		m.selectAt(p, 1, 1)
		m.endDrag()
		if cmd := m.selectAt(p, 1, 1); cmd != nil || p.scr.hasSel() || m.drag != nil || m.clicks != 2 {
			t.Fatal("double click on a blank cell should leave no selection or drag")
		}
	})
}

func TestDragStepTicks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		_, _ = p.scr.Write([]byte(numbered(1, 30)))
		m.selectAt(p, 0, 2)
		m.dragAt = point{1, 0}
		tick := m.dragStep(false)
		if tick == nil || !m.ticking || m.tickGen != 1 || p.scr.selText() != "5\n26\n2" {
			t.Fatalf("above: ticking %v gen %d selection %q", m.ticking, m.tickGen, p.scr.selText())
		}
		checkPaneScroll(t, p, true, 1)
		if m.dragStep(false) != nil || m.tickGen != 1 || !m.ticking {
			t.Fatal("repeated motion started another timer")
		}
		checkPaneScroll(t, p, true, 2)
		if msg := tick(); msg != (dragTickMsg{gen: 1}) {
			t.Fatalf("tick: %v", msg)
		}
		m.dragAt = point{1, 5}
		if m.dragStep(true) == nil || m.tickGen != 1 || !m.ticking || p.scr.selText() != "27\n28\n29" {
			t.Fatalf("bottom: ticking %v gen %d selection %q", m.ticking, m.tickGen, p.scr.selText())
		}
		checkPaneScroll(t, p, true, 1)
		if m.dragStep(true) == nil {
			t.Fatal("last scroll step did not schedule a tick")
		}
		checkPaneScroll(t, p, false, 0)
		if m.dragStep(true) != nil || m.ticking || m.tickGen != 1 || p.scr.selText() != "27\n28\n29\n30" {
			t.Fatalf("live: ticking %v gen %d selection %q", m.ticking, m.tickGen, p.scr.selText())
		}
		m.dragAt = point{0, 0}
		if m.dragStep(false) == nil || !m.ticking || m.tickGen != 2 {
			t.Fatal("new drag scroll did not advance the generation")
		}
		m.ov = &text{}
		if m.dragStep(true) != nil || m.drag != nil || m.ticking || m.tickGen != 3 {
			t.Fatal("overlay did not cancel the drag and invalidate its tick")
		}
	})
}

func TestPointerClicksAcrossTabs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, first, _ := mousePanes(t)
		second := mkPane("next.example.com", true, 0)
		t.Cleanup(second.scr.close)
		second.t = &tab{num: 2, root: &node{p: second}, focus: second}
		m.tabs = append(m.tabs, second.t)
		writeScreen(t, first.scr, "alpha")
		writeScreen(t, second.scr, "clean")
		m.selectAt(first, 1, 1)
		m.endDrag()
		m.active = 2
		if cmd := m.selectAt(second, 1, 1); cmd != nil || second.scr.hasSel() || m.clicks != 1 {
			t.Fatal("a single click in the second tab copied a word")
		}
		m.endDrag()
		if cmd := m.selectAt(second, 1, 1); cmd == nil || second.scr.selText() != "clean" {
			t.Fatal("a double click in the same tab did not copy a word")
		}
	})
}

func TestPointerClicksAcrossPanes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, first, second := mousePanes(t)
		writeScreen(t, first.scr, "alpha")
		writeScreen(t, second.scr, "clean")
		m.selectAt(first, 1, 1)
		m.endDrag()
		m.tab().remove(first)
		m.tab().focus = second
		if cmd := m.selectAt(second, 1, 1); cmd != nil || second.scr.hasSel() || m.clicks != 1 {
			t.Fatal("a click in the remaining pane copied a word")
		}
	})
}

func TestPointerClickInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		writeScreen(t, p.scr, "hello world")
		m.selectAt(p, 1, 1)
		m.endDrag()
		time.Sleep(399 * time.Millisecond)
		if cmd := m.selectAt(p, 1, 1); cmd == nil || p.scr.selText() != "hello" {
			t.Fatal("second click did not select the word")
		}
		time.Sleep(399 * time.Millisecond)
		if cmd := m.selectAt(p, 1, 1); cmd == nil || p.scr.selText() != "hello world" {
			t.Fatal("third click did not select the line")
		}
		checkNewDrag := func() {
			t.Helper()
			if cmd := m.selectAt(p, 1, 1); cmd != nil || m.clicks != 1 || m.drag != p || p.scr.hasSel() {
				t.Fatal("expected a new drag")
			}
			m.dragAt = point{4, 1}
			m.dragStep(false)
			if got := p.scr.selText(); got != "ello" {
				t.Fatalf("drag selected %q, want ello", got)
			}
			if m.endDrag() == nil {
				t.Fatal("releasing the drag did not queue a copy")
			}
		}
		time.Sleep(399 * time.Millisecond)
		checkNewDrag()
		time.Sleep(400 * time.Millisecond)
		checkNewDrag()
	})
}

func TestPointerClicksOnGuest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		other := mkPane("next.example.com", true, 0)
		t.Cleanup(other.scr.close)
		other.t = &tab{num: 2, root: &node{p: other}, focus: other}
		m.tabs = append(m.tabs, other.t)
		m.insertGuest(other.t, p)
		other.t.zoom, other.t.focus = true, p
		writeScreen(t, p.scr, "hello world")
		m.selectAt(p, 1, 1)
		m.endDrag()
		m.active = 2
		if cmd := m.selectAt(p, 1, 1); cmd != nil || m.clicks != 1 || m.drag != p {
			t.Fatal("click on the guest continued a click in its home tab")
		}
		m.endDrag()
		if cmd := m.selectAt(p, 1, 1); cmd == nil || p.scr.selText() != "hello" {
			t.Fatal("second click on the guest did not select the word")
		}
	})
}

func TestPointerClickOnExitStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, left, right := mousePanes(t)
		writeScreen(t, left.scr, "hello world")
		writeScreen(t, right.scr, "world")
		right.done = true
		m.selectAt(left, 1, 1)
		m.endDrag()
		left.scr.selLine(0)
		right.scr.selLine(0)
		at := m.pressAt
		time.Sleep(100 * time.Millisecond)
		if cmd := m.selectAt(right, 22, 5); cmd != nil || m.drag != nil || left.scr.hasSel() || right.scr.hasSel() {
			t.Fatal("status click must clear selections without starting a drag")
		}
		if !m.pressAt.Equal(at) {
			t.Fatal("status click changed the time of the previous click")
		}
		if cmd := m.selectAt(left, 1, 1); cmd == nil || left.scr.selText() != "hello" {
			t.Fatal("status click interrupted the previous word selection")
		}
	})
}

func TestPointerCanceledOverlayPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, left, _ := mousePanes(t)
		in := trackMouse(left)
		m.ov = &text{ttl: "keys"}
		press := tea.MouseClickMsg{X: 2, Y: 2, Button: tea.MouseLeft}
		m.Update(press)
		m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		m.Update(tea.MouseReleaseMsg(press))
		synctest.Wait()
		in.take(t, "")

		_, _ = left.scr.Write([]byte("\x1b[?1002l\x1b[?1003h"))
		m.Update(tea.MouseMotionMsg{X: 2, Y: 2, Button: tea.MouseNone})
		synctest.Wait()
		in.take(t, "\x1b[<35;3;2M")
	})
}

func TestPointerCanceledOverlayMotion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, left, _ := mousePanes(t)
		in := trackMouse(left)
		press := tea.MouseClickMsg{X: 2, Y: 2, Button: tea.MouseLeft}
		motion := tea.MouseMotionMsg{X: 8, Y: 2, Button: tea.MouseLeft}
		for _, moveFirst := range []bool{false, true} {
			m.ov = &text{ttl: "keys"}
			m.Update(press)
			if moveFirst {
				m.Update(motion)
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
			m.Update(motion)
			m.Update(tea.MouseWheelMsg{X: 2, Y: 2, Button: tea.MouseWheelDown})
			m.Update(motion)
			synctest.Wait()
			in.take(t, "\x1b[<65;3;2M")

			m.Update(press)
			m.Update(tea.MouseReleaseMsg(press))
			synctest.Wait()
			in.take(t, "\x1b[<0;3;2M\x1b[<0;3;2m")
		}
	})
}
