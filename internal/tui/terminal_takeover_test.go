package tui

import (
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestTakeoverCancelsSelection(t *testing.T) {
	m, left, right := mousePanes(t)
	writeScreen(t, left.scr, "hello")
	m.selectAt(left, 1, 1)
	m.dragAt = point{3, 1}
	m.dragStep(false)
	if left.scr.selText() != "ell" {
		t.Fatal("expected a drag selection")
	}
	right.scr.selLine(0)
	m.ticking = true
	gen, seq := m.tickGen, clipSeq.Load()
	var out terminalOutput
	out.clientModes(m, attachedMsg{id: 2})
	if _, handled := m.guardKey(tea.KeyPressMsg{Code: 'x'}); handled || clipSeq.Load() != seq {
		t.Fatal("first key finished the old drag")
	}
	if m.drag != nil || m.ticking || m.tickGen == gen || left.scr.hasSel() {
		t.Fatal("drag or scroll tick survived takeover")
	}
	if !right.scr.hasSel() || m.tab().focus != left {
		t.Fatal("takeover changed another selection or pane focus")
	}
}

func TestTakeoverRestartsPaneClicks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		writeScreen(t, p.scr, "hello world")
		var out terminalOutput
		m.selectAt(p, 1, 1)
		m.endDrag()
		out.clientModes(m, attachedMsg{id: 2})
		if m.selectAt(p, 1, 1) != nil || m.drag != p {
			t.Fatal("first press continued the previous client's click")
		}
		m.endDrag()
		if m.selectAt(p, 1, 1) == nil || p.scr.selText() != "hello" {
			t.Fatal("expected a word selection")
		}
		out.clientModes(m, attachedMsg{id: 3})
		if p.scr.hasSel() || m.selectAt(p, 1, 1) != nil || m.clicks != 1 {
			t.Fatal("word highlight or click count survived takeover")
		}
	})
}

func TestTakeoverForgetsMousePress(t *testing.T) {
	m, _, right := mousePanes(t)
	view := &menu{cur: 1}
	m.ov, m.cur, m.marked = view, 3, []string{"web"}
	m.down, m.clickRow, m.clickAt = &point{1, 3}, m.cur, time.Now()
	m.mouseDrag, m.mouseButton, m.border = right, tea.MouseRight, &borderDrag{}
	var out terminalOutput
	out.clientModes(m, attachedMsg{id: 2})
	if m.down != nil || !m.clickAt.IsZero() || m.mouseDrag != nil || m.mouseButton != tea.MouseNone || m.border != nil {
		t.Fatal("pending click, forwarded drag or border drag survived takeover")
	}
	if m.ov != view || m.cur != 3 || len(m.marked) != 1 || m.marked[0] != "web" {
		t.Fatal("takeover changed the open menu or host selection")
	}
}
