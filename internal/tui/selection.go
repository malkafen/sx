package tui

import (
	"time"
	"unicode/utf8"
	"weak"

	tea "github.com/charmbracelet/bubbletea"
)

// dragScroll is how often a drag held above or below its pane scrolls it;
// terminals report no motion while the mouse stands still.
const dragScroll = 50 * time.Millisecond

// dragTickMsg scrolls the pane of the drag once more, if gen is still the
// current run of ticks.
type dragTickMsg struct{ gen int }

type copiedMsg struct {
	n     int
	err   error
	label string
}

// selectAt starts a selection in pane p at the cell x, y, or selects and
// copies a word or a line on the second or third quick click there. Older
// selections of the tab are dropped.
func (m *model) selectAt(p *pane, x, y int) tea.Cmd {
	t := m.tab()
	m.clearSel()
	c := m.areas(t)[p]
	row, col := y-1-c.y, x-c.x // y-1: below the tab bar
	if row == c.h-1 && p.showStatus(c.h) {
		return nil
	}
	pt := point{x, y}
	m.recordClick(t, p, pt)
	switch m.clicks {
	case 2:
		if p.scr.selWord(row, col) {
			return copySel(p)
		}
		return nil
	case 3:
		p.scr.selLine(row)
		return copySel(p)
	}
	m.drag, m.dragAt = p, pt
	p.scr.selStart(row, col)
	return nil
}

func (m *model) recordClick(t *tab, p *pane, pt point) {
	samePane := m.pressTab.Value() == t && m.pressScr.Value() == p.scr
	if samePane && m.clicks > 0 && m.clicks < 3 && pt == m.pressPt && time.Since(m.pressAt) < doubleClick {
		m.clicks++
	} else {
		m.clicks = 1
	}
	m.pressTab, m.pressScr = weak.Make(t), weak.Make(p.scr)
	m.pressPt, m.pressAt = pt, time.Now()
}

// dragStep moves the head of the selection to the pointer. Above or below
// the pane it scrolls the pane a line and keeps doing so on a tick while
// the pointer stays there; tick tells that this step is one.
func (m *model) dragStep(tick bool) tea.Cmd {
	p, t := m.drag, m.tab()
	var c rect
	ok := false
	if t != nil && m.ov == nil {
		c, ok = m.areas(t)[p]
	}
	if !ok {
		m.stopDrag()
		return nil
	}
	row, col := m.dragAt.y-1-c.y, max(0, min(c.w-1, m.dragAt.x-c.x))
	below := c.h
	if _, sh := m.sessionSize(); c.y+c.h >= sh {
		below = c.h - 1 // nothing is below the pane: its last row scrolls down
	}
	on := p.scr.scrollPos().on
	switch {
	case row < 0:
		p.scrollLine(true)
		row = 0
	case row >= below && on:
		p.scrollLine(false)
		row = c.h - 1
	default:
		m.ticking = false
		p.scr.selTo(min(row, c.h-1), col)
		return nil
	}
	p.scr.selTo(row, col)
	return m.nextDragTick(tick)
}

func (m *model) nextDragTick(tick bool) tea.Cmd {
	if m.ticking && !tick {
		return nil
	}
	if !tick {
		m.ticking = true
		m.tickGen++
	}
	gen := m.tickGen
	return tea.Tick(dragScroll, func(time.Time) tea.Msg { return dragTickMsg{gen} })
}

// stopDrag forgets the drag; its pending ticks do nothing.
func (m *model) stopDrag() {
	m.drag, m.ticking = nil, false
	m.tickGen++
}

// endDrag finishes a drag; a selection is copied to the clipboard and its
// highlight dropped.
func (m *model) endDrag() tea.Cmd {
	p := m.drag
	m.stopDrag()
	if p == nil || !p.scr.hasSel() {
		return nil
	}
	cmd := copySel(p)
	p.scr.selClear()
	return cmd
}

func (m *model) clearSel() {
	if t := m.tab(); t != nil {
		for _, q := range t.root.panes() {
			q.scr.selClear()
		}
	}
}

func copySel(p *pane) tea.Cmd {
	s := p.scr.selText()
	if s == "" {
		return nil
	}
	at := clipSeq.Add(1)
	return func() tea.Msg {
		ok, err := copyNewer(at, s)
		if !ok {
			return nil
		}
		return copiedMsg{n: utf8.RuneCountInString(s), err: err}
	}
}
