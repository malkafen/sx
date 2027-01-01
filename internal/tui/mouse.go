package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

const doubleClick = 400 * time.Millisecond

type point struct{ x, y int }

// pointer handles a mouse report. A press on a pane focuses it and starts
// a selection of its text there; a drag extends it, scrolling the pane's
// history past its top or bottom edge, and the release copies it and drops
// the highlight. Two and three quick clicks select and copy a word and a
// line. A drag from a border between panes moves it. Elsewhere a press
// moves the host cursor, and a release without a drag clicks a tab, a menu
// item or (twice) a host.
func (m *model) pointer(e pointerEvent) tea.Cmd {
	if buttonPress(e) {
		m.mouseDrag = nil // a release may have been lost outside the terminal
		m.down, m.uiPress = nil, false
		m.border = nil
		m.repeatTill = time.Time{}
	} else if m.uiPress && e.Action != mousePress {
		m.uiPress = e.Action != mouseRelease
		if m.down == nil {
			return nil
		}
	}
	if m.dragHeldBorder(e) {
		return nil
	}
	if cmd, handled := m.pressBorder(e); handled {
		return cmd
	}
	if m.forwardDrag(e) {
		return nil
	}
	if cmd, handled := m.forwardMouse(e); handled {
		return cmd
	}
	return m.localPointer(e)
}

func buttonPress(e pointerEvent) bool {
	return e.Action == mousePress && !e.wheel()
}

func (m *model) dragHeldBorder(e pointerEvent) bool {
	d := m.border
	if d == nil {
		return false
	}
	switch {
	case e.Action == mouseMotion && e.Button == tea.MouseLeft:
		m.dragBorder(d, e.X, e.Y-1)
		return true
	case e.Action == mouseRelease:
		m.dragBorder(d, e.X, e.Y-1)
		m.border = nil
		return true
	}
	m.border = nil // its release was lost
	return false
}

func (m *model) pressBorder(e pointerEvent) (tea.Cmd, bool) {
	if e.Action != mousePress || e.Button != tea.MouseLeft || m.ov != nil {
		return nil, false
	}
	t := m.tab()
	if t == nil {
		return nil, false
	}
	n := m.borderAt(t, e.X, e.Y-1)
	if n == nil {
		return nil, false
	}
	done := m.endDrag()
	m.clearSel()
	m.border = &borderDrag{t, n, n.a, n.b}
	return done, true
}

func (m *model) forwardDrag(e pointerEvent) bool {
	p := m.mouseDrag
	if p == nil || (e.Action != mouseMotion && e.Action != mouseRelease) {
		return false
	}
	if e.Button == tea.MouseNone && e.Action == mouseRelease {
		e.Button = m.mouseButton
	}
	if e.Action == mouseRelease {
		m.mouseDrag = nil
	}
	m.sendDrag(p, e)
	return true
}

func (m *model) sendDrag(p *pane, e pointerEvent) {
	t := m.tab()
	if t == nil || m.ov != nil || e.Mod&tea.ModAlt != 0 || !p.scr.mouseOn() {
		return
	}
	c, ok := m.areas(t)[p]
	if !ok || c.w <= 0 || c.h <= 0 {
		return
	}
	if !p.scr.scrollPos().on {
		p.scr.sendMouse(e, max(0, min(c.w-1, e.X-c.x)), max(0, min(c.h-1, e.Y-1-c.y)))
	}
}

func (m *model) forwardMouse(e pointerEvent) (tea.Cmd, bool) {
	if (m.drag != nil && !buttonPress(e)) || m.down != nil || m.ov != nil || e.Mod&tea.ModAlt != 0 {
		return nil, false
	}
	t := m.tab()
	if t == nil {
		return nil, false
	}
	p := m.mousePane(t, e.X, e.Y-1)
	if p == nil {
		return nil, false
	}
	c := m.areas(t)[p]
	var done tea.Cmd
	if buttonPress(e) {
		done = m.endDrag()
		t.focus = p
		m.mouseDrag, m.mouseButton = p, e.Button
		m.clearSel()
	}
	p.scr.sendMouse(e, e.X-c.x, e.Y-1-c.y)
	return done, true
}

func (m *model) mousePane(t *tab, x, y int) *pane {
	p := m.paneAt(t, x, y)
	if p == nil || p.done || !p.scr.mouseOn() {
		return nil
	}
	if p.scr.scrollPos().on {
		return nil
	}
	return p
}

func (m *model) localPointer(e pointerEvent) tea.Cmd {
	switch {
	case e.Action == mouseRelease:
		if d := m.down; d != nil {
			m.down = nil
			return m.release(d.x, d.y)
		}
		done := m.endDrag()
		m.clearSel()
		return done
	case e.Button != tea.MouseLeft:
		done := m.endDrag() // a release tmux did not report
		m.wheel(e)
		return done
	case e.Action == mousePress:
		done := m.endDrag()
		m.down = &point{e.X, e.Y}
		if p := m.press(e.X, e.Y); p != nil {
			m.down = nil
			return tea.Batch(done, m.selectAt(p, e.X, e.Y))
		}
		m.uiPress = true
		return done
	case e.Action == mouseMotion:
		return m.pointerMotion(e)
	}
	return nil
}

func (m *model) pointerMotion(e pointerEvent) tea.Cmd {
	if m.drag != nil {
		m.dragAt = point{e.X, e.Y}
		return m.dragStep(false)
	}
	if d := m.down; d != nil && (e.Y != d.y || e.X < d.x-1 || e.X > d.x+1) {
		m.down = nil
	}
	return nil
}

// target is what a click at x, y hits: a tab (0 = host list), a menu item,
// a host of the list or a pane; -1 and nil are none.
type target struct {
	tab, item, host int
	pane            *pane
}

func (m *model) hit(x, y int) target {
	h := target{tab: -1, item: -1, host: -1}
	if m.hasTabs() {
		if y == 0 {
			if m.ov == nil {
				h.tab = m.tabAt(x)
			}
			return h
		}
		y-- // below the tab bar
	}
	if u, ok := m.ov.(*menu); ok {
		h.item = m.menuItemAt(u, y)
		return h
	}
	if m.ov != nil {
		return h
	}
	if t := m.tab(); t != nil {
		h.pane = m.paneAt(t, x, y)
		return h
	}
	h.host = m.hostRowAt(y)
	return h
}

func (m *model) menuItemAt(u *menu, y int) int {
	// The menu reserves its first row above the items.
	if row := y - 2; row >= 0 && row < m.overlayHeight()-1 && u.top+row < len(u.items) {
		return u.top + row
	}
	return -1
}

func (m *model) hostRowAt(y int) int {
	row := y - 3 // frame, search line and header
	if m.listRules() {
		row--
	}
	if row == 0 && len(m.searchCompletion().matches) > 0 {
		return -1
	}
	if i := m.top + row; row >= 0 && row < m.listHeight() && i < len(m.shown) {
		return i
	}
	return -1
}

// press focuses the pane or selects the host under x, y; it returns the
// pane pressed.
func (m *model) press(x, y int) *pane {
	h := m.hit(x, y)
	switch {
	case h.pane != nil:
		m.tab().focus = h.pane
	case h.host >= 0:
		m.pending = ""
		m.cur = h.host
	}
	return h.pane
}

// release finishes a click at x, y: it switches the tab, runs the menu item
// or, on the second click on a host, connects.
func (m *model) release(x, y int) tea.Cmd {
	h := m.hit(x, y)
	if h.host < 0 {
		m.clickAt = time.Time{}
	}
	switch {
	case h.tab >= 0:
		m.switchTab(h.tab)
	case h.item >= 0:
		u := m.ov.(*menu)
		if u.items[h.item].run == nil {
			return nil
		}
		u.cur = h.item
		m.close(u)
		return u.items[h.item].run(m)
	case h.host >= 0 && h.host == m.cur && m.pasting == nil:
		if h.host == m.clickRow && time.Since(m.clickAt) < doubleClick {
			m.clickAt = time.Time{}
			m.search(false)
			return m.openSelection(nil)
		}
		m.clickRow, m.clickAt = h.host, time.Now()
	}
	return nil
}

// wheelStep is the number of lines one notch of the mouse wheel scrolls.
const wheelStep = 3

// wheel handles the mouse wheel: it scrolls a text window, moves the host
// list cursor, or scrolls the pane under the pointer. The wheel enters the
// scroll mode of a pane and leaves it at the bottom; a full-screen program
// gets arrow keys instead.
func (m *model) wheel(e pointerEvent) {
	up := e.Button == tea.MouseWheelUp
	if e.Action != mousePress || !up && e.Button != tea.MouseWheelDown {
		return
	}
	key := tea.KeyPressMsg{Code: tea.KeyDown}
	if up {
		key.Code = tea.KeyUp
	}
	if m.ov != nil {
		m.wheelText(key)
		return
	}
	t := m.tab()
	if t == nil {
		m.wheelList(up)
		return
	}
	p := m.paneAt(t, e.X, e.Y-1) // below the tab bar
	if p != nil {
		p.wheel(up, key)
	}
}

func (m *model) wheelText(key tea.KeyPressMsg) {
	if t, ok := m.ov.(*text); ok {
		for range wheelStep {
			t.update(m, key)
		}
	}
}

func (m *model) wheelList(up bool) {
	m.pending = ""
	if up {
		m.cur = max(0, m.cur-1)
	} else {
		m.cur = min(max(0, len(m.shown)-1), m.cur+1)
	}
}

func (p *pane) wheel(up bool, key tea.KeyPressMsg) {
	pos := p.scr.scrollPos()
	switch {
	case pos.on && up:
		p.scr.scrollBy(wheelStep)
	case pos.on && pos.offset <= wheelStep:
		p.scr.setScroll(false)
	case pos.on:
		p.scr.scrollBy(-wheelStep)
	case p.scr.alt():
		p.wheelAlt(key)
	case up && pos.total > 0:
		p.scr.setScroll(true)
		p.scr.scrollBy(wheelStep)
	}
}

func (p *pane) wheelAlt(key tea.KeyPressMsg) {
	if !p.done {
		for range wheelStep {
			p.scr.wheelKey(key)
		}
	}
}
