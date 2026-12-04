package tui

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/malkafen/sx/internal/app"
)

// Panes: a tab is a binary tree of panes like in tmux. A split node puts
// a and b side by side (wide) or one above the other; ratio is the share of
// a. With more than one pane every pane has a title line with its host.

type pane struct {
	t       *tab
	s       *app.Session
	c       *connecting // source of the session events
	scr     *screen
	done    bool // ssh exited; the pane waits for enter
	closing bool // closed by the user or on quit
	sync    bool // receives the keys typed in any sync pane of its tab
	st      paneStats
	gone    chan struct{}
}

type node struct {
	p      *pane // leaf
	wide   bool  // a | b, otherwise a above b
	ratio  float64
	a, b   *node
	parent *node
}

type rect struct{ x, y, w, h int }

type paneOutputMsg struct{ p *pane }

// watch waits for output of the pane's session.
func (p *pane) watch() tea.Cmd {
	return func() tea.Msg {
		select {
		case <-p.scr.changed:
		case <-p.gone:
			return nil
		}
		time.Sleep(10 * time.Millisecond) // draw bursts of output at once
		return paneOutputMsg{p}
	}
}

func (p *pane) label() string { return p.s.Label() }

// ok: the session exited successfully (login succeeded, command exit 0).
func (p *pane) ok() bool { return p.s.Result.Authed && p.s.Result.Code == 0 }

// panes lists the leaves from left to right, top to bottom.
func (n *node) panes() []*pane {
	if n == nil {
		return nil
	}
	if n.p != nil {
		return []*pane{n.p}
	}
	return append(n.a.panes(), n.b.panes()...)
}

func (n *node) find(p *pane) *node {
	if n == nil {
		return nil
	}
	if n.p == p {
		return n
	}
	if x := n.a.find(p); x != nil {
		return x
	}
	return n.b.find(p)
}

// split puts q next to the leaf of p: right of it (wide) or below.
func (t *tab) split(p, q *pane, wide bool) {
	q.t = t
	leaf := t.root.find(p)
	if leaf == nil {
		t.root = &node{p: q}
		return
	}
	old := &node{p: leaf.p, parent: leaf}
	leaf.p = nil
	leaf.wide, leaf.ratio = wide, 0.5
	leaf.a, leaf.b = old, &node{p: q, parent: leaf}
}

// remove takes p out of the tree; its sibling takes the place of the split.
func (t *tab) remove(p *pane) {
	leaf := t.root.find(p)
	if leaf == nil {
		return
	}
	par := leaf.parent
	if par == nil {
		t.root = nil
		return
	}
	sib := par.a
	if sib == leaf {
		sib = par.b
	}
	*par = node{p: sib.p, wide: sib.wide, ratio: sib.ratio, a: sib.a, b: sib.b, parent: par.parent}
	if par.a != nil {
		par.a.parent, par.b.parent = par, par
	}
}

// chain lays out panes in a row (wide) or a column with equal shares.
func chain(ps []*pane, wide bool) *node {
	if len(ps) == 1 {
		return &node{p: ps[0]}
	}
	n := &node{wide: wide, ratio: 1 / float64(len(ps)), a: &node{p: ps[0]}, b: chain(ps[1:], wide)}
	n.a.parent, n.b.parent = n, n
	return n
}

// tile arranges the panes of t in an even grid.
func (t *tab) tile() {
	ps := t.root.panes()
	if len(ps) == 0 {
		return
	}
	cols := int(math.Ceil(math.Sqrt(float64(len(ps)))))
	var rows []*node
	for i := 0; i < len(ps); i += cols {
		rows = append(rows, chain(ps[i:min(i+cols, len(ps))], true))
	}
	t.root = chainNodes(rows)
}

func chainNodes(ns []*node) *node {
	if len(ns) == 1 {
		return ns[0]
	}
	n := &node{ratio: 1 / float64(len(ns)), a: ns[0], b: chainNodes(ns[1:])}
	n.a.parent, n.b.parent = n, n
	return n
}

// layout gives every pane its area (title line included) inside r.
func (n *node) layout(r rect, out map[*pane]rect) {
	if n == nil {
		return
	}
	if n.p != nil {
		out[n.p] = r
		return
	}
	if n.wide {
		aw := max(1, min(r.w-2, int(float64(r.w-1)*n.ratio+0.5)))
		n.a.layout(rect{r.x, r.y, aw, r.h}, out)
		n.b.layout(rect{r.x + aw + 1, r.y, max(1, r.w-aw-1), r.h}, out)
		return
	}
	ah := max(1, min(r.h-1, int(float64(r.h)*n.ratio+0.5)))
	n.a.layout(rect{r.x, r.y, r.w, ah}, out)
	n.b.layout(rect{r.x, r.y + ah, r.w, max(1, r.h-ah)}, out)
}

// areas maps the visible panes of t to their areas below the tab bar.
func (m *model) areas(t *tab) map[*pane]rect {
	w, h := m.sessionSize()
	out := map[*pane]rect{}
	if t.zoom && t.focus != nil {
		out[t.focus] = rect{0, 0, w, h}
		return out
	}
	t.root.layout(rect{0, 0, w, h}, out)
	return out
}

// titled: with several panes each has a title line.
func (t *tab) titled() bool { return !t.zoom && t.root != nil && t.root.p == nil }

// content is the terminal part of a pane area.
func (t *tab) content(r rect) rect {
	if t.titled() {
		return rect{r.x, r.y + 1, r.w, max(1, r.h-1)}
	}
	return r
}

// relayout resizes the terminals of t after a change of the tree or window.
func (m *model) relayout(t *tab) {
	for p, r := range m.areas(t) {
		c := t.content(r)
		p.scr.resize(c.w, c.h)
		if !p.done {
			p.s.Resize(c.h, c.w)
		}
	}
}

// render draws the tree of t into exactly w×h cells.
func (m *model) render(t *tab) []string {
	w, h := m.sessionSize()
	if t.zoom && t.focus != nil {
		return m.renderPane(t, t.focus, w, h)
	}
	return m.renderNode(t, t.root, w, h)
}

func (m *model) renderNode(t *tab, n *node, w, h int) []string {
	if n.p != nil {
		return m.renderPane(t, n.p, w, h)
	}
	if n.wide {
		aw := max(1, min(w-2, int(float64(w-1)*n.ratio+0.5)))
		a, b := m.renderNode(t, n.a, aw, h), m.renderNode(t, n.b, max(1, w-aw-1), h)
		sep := stBorder.Render("│")
		out := make([]string, h)
		for i := range out {
			out[i] = a[i] + sep + b[i]
		}
		return out
	}
	ah := max(1, min(h-1, int(float64(h)*n.ratio+0.5)))
	return append(m.renderNode(t, n.a, w, ah), m.renderNode(t, n.b, w, max(1, h-ah))...)
}

func (m *model) renderPane(t *tab, p *pane, w, h int) []string {
	focus := p == t.focus
	var out []string
	if t.titled() {
		out = append(out, paneTitle(p, focus, w))
		h--
	}
	lines := p.scr.lines(focus && !p.done && !m.prefix && m.ov == nil)
	for i := 0; i < h; i++ {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		out = append(out, pad(l, w))
	}
	if p.done && h > 0 {
		r := p.s.Result
		what := "pane"
		if !t.titled() {
			what = "tab"
		}
		msg := fmt.Sprintf(" %s: exit %d · press Enter to close the %s ", p.label(), r.Code, what)
		switch {
		case r.Lost():
			msg = fmt.Sprintf(" %s · press Enter to close the %s ", lostMsg(p.label(), r), what)
		case !r.Authed && r.LastLine != "":
			msg = fmt.Sprintf(" %s: %s · press Enter to close the %s ", p.label(), r.LastLine, what)
		}
		out[len(out)-1] = stSel.Render(pad(msg, w))
	}
	return out
}

func paneTitle(p *pane, focus bool, w int) string {
	s := " " + p.label()
	if p.sync {
		s = " ⇉" + s
	}
	if p.done {
		if p.ok() {
			s += " ✓"
		} else {
			s += " ✗"
		}
	}
	if l := p.scrollLabel(); l != "" {
		s += " · " + l
	}
	s += " "
	if focus {
		s = pad(s, min(w, lipgloss.Width(s)))
		return stTabOn.Render(s) + stBar.Render(strings.Repeat(" ", max(0, w-lipgloss.Width(s))))
	}
	if p.sync {
		return stBar.Foreground(lipgloss.Color("179")).Render(pad(s, w))
	}
	return stBar.Foreground(lipgloss.Color("245")).Render(pad(s, w))
}

// scrollLabel is the indicator of a pane in scroll mode, empty otherwise.
func (p *pane) scrollLabel() string {
	on, off, n, _ := p.scr.scrollPos()
	if !on {
		return ""
	}
	return fmt.Sprintf("scroll %d/%d · q quit · ↑↓ pgup pgdn", off, n)
}

// scrollKey moves the view of a pane in scroll mode; no key goes to ssh.
func (p *pane) scrollKey(k tea.KeyMsg) {
	_, _, _, page := p.scr.scrollPos()
	const all = 1 << 30
	switch k.String() {
	case "up", "k":
		p.scr.scrollBy(1)
	case "down", "j":
		p.scr.scrollBy(-1)
	case "pgup", "b", "ctrl+b":
		p.scr.scrollBy(page)
	case "pgdown", "f", "ctrl+f", " ":
		p.scr.scrollBy(-page)
	case "ctrl+u":
		p.scr.scrollBy(max(1, page/2))
	case "ctrl+d":
		p.scr.scrollBy(-max(1, page/2))
	case "g", "home":
		p.scr.scrollBy(all)
	case "G", "end":
		p.scr.scrollBy(-all)
	case "q", "esc", "enter", "ctrl+c":
		p.scr.setScroll(false)
	}
}

// doubleClick is the longest time between the two clicks of a double click.
const doubleClick = 400 * time.Millisecond

// dragScroll is how often a drag held above or below its pane scrolls it;
// terminals report no motion while the mouse stands still.
const dragScroll = 50 * time.Millisecond

// point is a cell of the screen.
type point struct{ x, y int }

// dragTickMsg scrolls the pane of the drag once more, if gen is still the
// current run of ticks.
type dragTickMsg struct{ gen int }

// copiedMsg reports the copy of n characters to the clipboard.
type copiedMsg struct {
	n   int
	err error
}

// pointer handles a mouse report. A press on a pane focuses it and starts
// a selection of its text there; a drag extends it, scrolling the pane's
// history past its top or bottom edge, and the release copies it. Two and
// three quick clicks select and copy a word and a line. Elsewhere a press
// moves the host cursor, and a release without a drag clicks a tab, a menu
// item or (twice) a host.
func (m *model) pointer(e tea.MouseMsg) tea.Cmd {
	switch {
	case e.Action == tea.MouseActionRelease:
		if d := m.down; d != nil {
			m.down = nil
			return m.release(d.x, d.y)
		}
		return m.endDrag()
	case e.Button != tea.MouseButtonLeft:
		done := m.endDrag() // a release tmux did not report
		m.wheel(e)
		return done
	case e.Action == tea.MouseActionPress:
		done := m.endDrag()
		m.down = &point{e.X, e.Y}
		if p := m.press(e.X, e.Y); p != nil {
			m.down = nil
			return tea.Batch(done, m.selectAt(p, e.X, e.Y))
		}
		return done
	case e.Action == tea.MouseActionMotion:
		if m.drag != nil {
			m.dragAt = point{e.X, e.Y}
			return m.dragStep(false)
		}
		if d := m.down; d != nil && (e.Y != d.y || e.X < d.x-1 || e.X > d.x+1) {
			m.down = nil
		}
	}
	return nil
}

// selectAt starts a selection in pane p at the cell x, y, or selects and
// copies a word or a line on the second or third quick click there. Older
// selections of the tab are dropped.
func (m *model) selectAt(p *pane, x, y int) tea.Cmd {
	t := m.tab()
	for _, q := range t.root.panes() {
		q.scr.selClear()
	}
	c := t.content(m.areas(t)[p])
	row, col := y-1-c.y, x-c.x // y-1: below the tab bar
	if row < 0 {
		m.clicks = 0 // the title line
		return nil
	}
	pt := point{x, y}
	if m.clicks > 0 && m.clicks < 3 && pt == m.pressPt && time.Since(m.pressAt) < doubleClick {
		m.clicks++
	} else {
		m.clicks = 1
	}
	m.pressPt, m.pressAt = pt, time.Now()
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

// dragStep moves the head of the selection to the pointer. Above or below
// the pane it scrolls the pane a line and keeps doing so on a tick while
// the pointer stays there; tick tells that this step is one.
func (m *model) dragStep(tick bool) tea.Cmd {
	p, t := m.drag, m.tab()
	var r rect
	ok := false
	if t != nil && m.ov == nil {
		r, ok = m.areas(t)[p]
	}
	if !ok {
		m.stopDrag()
		return nil
	}
	c := t.content(r)
	row, col := m.dragAt.y-1-c.y, max(0, min(c.w-1, m.dragAt.x-c.x))
	below := c.h
	if _, sh := m.sessionSize(); c.y+c.h >= sh {
		below = c.h - 1 // nothing is below the pane: its last row scrolls down
	}
	on, _, _, _ := p.scr.scrollPos()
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

// endDrag finishes a drag; a selection is copied to the clipboard.
func (m *model) endDrag() tea.Cmd {
	p := m.drag
	m.stopDrag()
	if p == nil || !p.scr.hasSel() {
		return nil
	}
	return copySel(p)
}

// copySel copies the selected text of p to the clipboard.
func copySel(p *pane) tea.Cmd {
	s := p.scr.selText()
	if s == "" {
		return nil
	}
	return func() tea.Msg { return copiedMsg{utf8.RuneCountInString(s), copyText(s)} }
}

// scrollLine scrolls a pane a line into its history (up) or back, leaving
// the scroll mode at the bottom; a remote alternate screen does not scroll.
func (p *pane) scrollLine(up bool) {
	on, off, n, _ := p.scr.scrollPos()
	switch {
	case on && up:
		p.scr.scrollBy(1)
	case on && off <= 1:
		p.scr.setScroll(false)
	case on:
		p.scr.scrollBy(-1)
	case up && n > 0 && !p.scr.alt():
		p.scr.setScroll(true)
		p.scr.scrollBy(1)
	}
}

// target is what a click at x, y hits: a tab (0 = host list), a menu item,
// a host of the list or a pane; -1 and nil are none.
type target struct {
	tab, item, host int
	pane            *pane
}

func (m *model) hit(x, y int) target {
	h := target{tab: -1, item: -1, host: -1}
	if len(m.tabs) > 0 {
		if y == 0 {
			if m.ov == nil {
				h.tab = m.tabAt(x)
			}
			return h
		}
		y-- // below the tab bar
	}
	if u, ok := m.ov.(*menu); ok {
		// the frame and an empty line; listView shows listHeight()+5 lines
		if i := y - 2; i >= 0 && i < len(u.items) && i < m.listHeight()+4 {
			h.item = i
		}
		return h
	}
	if m.ov != nil {
		return h
	}
	if t := m.tab(); t != nil {
		h.pane = m.paneAt(t, x, y)
		return h
	}
	row := y - 4 // the frame, search line, rule and header
	if i := m.top + row; row >= 0 && row < m.listHeight() && i < len(m.shown) {
		h.host = i
	}
	return h
}

// press focuses the pane or selects the host under x, y; it returns the
// pane pressed.
func (m *model) press(x, y int) *pane {
	h := m.hit(x, y)
	switch {
	case h.pane != nil:
		m.tab().focus = h.pane
	case h.host >= 0:
		m.cur = h.host
	}
	return h.pane
}

// release finishes a click at x, y: it switches the tab, runs the menu item
// or, on the second click on a host, connects.
func (m *model) release(x, y int) tea.Cmd {
	h := m.hit(x, y)
	switch {
	case h.tab >= 0:
		if m.picking != nil && h.tab != 0 {
			m.cancelPick()
		}
		m.switchTab(h.tab)
	case h.item >= 0:
		u := m.ov.(*menu)
		u.cur = h.item
		m.close(u)
		return u.items[h.item].run(m)
	case h.host >= 0 && h.host == m.cur:
		if h.host == m.clickRow && time.Since(m.clickAt) < doubleClick {
			m.clickAt = time.Time{}
			return m.enter()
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
func (m *model) wheel(e tea.MouseMsg) {
	up := e.Button == tea.MouseButtonWheelUp
	if e.Action != tea.MouseActionPress || !up && e.Button != tea.MouseButtonWheelDown {
		return
	}
	key := tea.KeyMsg{Type: tea.KeyDown}
	if up {
		key.Type = tea.KeyUp
	}
	if m.ov != nil {
		if t, ok := m.ov.(*text); ok {
			for range wheelStep {
				t.update(m, key)
			}
		}
		return
	}
	t := m.tab()
	if t == nil {
		if up {
			m.cur = max(0, m.cur-1)
		} else {
			m.cur = min(max(0, len(m.shown)-1), m.cur+1)
		}
		return
	}
	p := m.paneAt(t, e.X, e.Y-1) // below the tab bar
	if p == nil {
		return
	}
	on, off, n, _ := p.scr.scrollPos()
	switch {
	case on && up:
		p.scr.scrollBy(wheelStep)
	case on && off <= wheelStep:
		p.scr.setScroll(false)
	case on:
		p.scr.scrollBy(-wheelStep)
	case p.scr.alt():
		if !p.done {
			for range wheelStep {
				p.scr.key(key)
			}
		}
	case up && n > 0:
		p.scr.setScroll(true)
		p.scr.scrollBy(wheelStep)
	}
}

// paneAt finds the pane of t whose area holds the cell x, y.
func (m *model) paneAt(t *tab, x, y int) *pane {
	for p, r := range m.areas(t) {
		if x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h {
			return p
		}
	}
	return nil
}

// neighbour finds the pane next to the focused one in a direction.
func (m *model) neighbour(t *tab, dir string) *pane {
	ar := m.areas(t)
	f, ok := ar[t.focus]
	if !ok {
		return nil
	}
	var best *pane
	bestD, bestO := math.MaxInt, -1
	for p, r := range ar {
		if p == t.focus {
			continue
		}
		var d, o int
		switch dir {
		case "left":
			d, o = f.x-(r.x+r.w), overlap(f.y, f.h, r.y, r.h)
		case "right":
			d, o = r.x-(f.x+f.w), overlap(f.y, f.h, r.y, r.h)
		case "up":
			d, o = f.y-(r.y+r.h), overlap(f.x, f.w, r.x, r.w)
		case "down":
			d, o = r.y-(f.y+f.h), overlap(f.x, f.w, r.x, r.w)
		}
		if d < 0 || o <= 0 {
			continue
		}
		if d < bestD || (d == bestD && o > bestO) {
			best, bestD, bestO = p, d, o
		}
	}
	return best
}

func overlap(a, al, b, bl int) int { return min(a+al, b+bl) - max(a, b) }
