package tui

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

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
		if !r.Authed && r.LastLine != "" {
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

// lendPoll is how often sx asks tmux whether its copy mode is still shown.
const lendPoll = 150 * time.Millisecond

// lendMsg reports whether tmux still shows its copy mode over sx.
type lendMsg struct{ busy bool }

// paneInMode tells whether tmux shows a mode (copy mode) over sx's pane.
var paneInMode = func() bool {
	args := []string{"display-message", "-p"}
	if p := os.Getenv("TMUX_PANE"); p != "" {
		args = append(args, "-t", p)
	}
	out, err := exec.Command("tmux", append(args, "#{pane_in_mode}")...).Output()
	return err == nil && strings.TrimSpace(string(out)) == "1"
}

func waitLent() tea.Cmd {
	return tea.Tick(lendPoll, func(time.Time) tea.Msg { return lendMsg{paneInMode()} })
}

// doubleClick is the longest time between the two clicks of a double click.
const doubleClick = 400 * time.Millisecond

// point is a cell of the screen.
type point struct{ x, y int }

// pointer handles a mouse report. A press on a pane focuses it and lends
// the mouse to tmux at once, so a drag there selects from the pressed cell
// with tmux's own copy mode. Elsewhere a press moves the host cursor, and a
// release without a drag clicks a tab, a menu item or (twice) a host; a
// drag lends the mouse then. The reports come back once tmux has left copy
// mode, so clicks and the wheel work again.
func (m *model) pointer(e tea.MouseMsg) tea.Cmd {
	if e.Button != tea.MouseButtonLeft {
		m.wheel(e)
		return nil
	}
	switch e.Action {
	case tea.MouseActionPress:
		m.down = &point{e.X, e.Y}
		if m.press(e.X, e.Y) {
			m.down = nil
			return m.lend()
		}
	case tea.MouseActionMotion:
		if d := m.down; d == nil || e.Y != d.y || e.X < d.x-1 || e.X > d.x+1 {
			m.down = nil
			return m.lend()
		}
	case tea.MouseActionRelease:
		if d := m.down; d != nil {
			m.down = nil
			return m.release(d.x, d.y)
		}
	}
	return nil
}

// lend turns the mouse reports off until tmux has left its copy mode.
func (m *model) lend() tea.Cmd {
	if !m.mouse || m.lent {
		return nil
	}
	m.lent = true
	return tea.Batch(tea.DisableMouse, waitLent())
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

// press focuses the pane or selects the host under x, y; it tells whether
// a pane was pressed.
func (m *model) press(x, y int) bool {
	h := m.hit(x, y)
	switch {
	case h.pane != nil:
		m.tab().focus = h.pane
		return true
	case h.host >= 0:
		m.cur = h.host
	}
	return false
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
