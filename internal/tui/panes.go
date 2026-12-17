package tui

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
)

// Panes: a tab is a binary tree of panes like in tmux. A split node puts
// a and b side by side (wide) or one above the other; ratio is the share of
// a. Borders as in tmux sit between the panes (a column between a and b
// side by side, a row between a above b); the border cells next to the
// focused pane are lit.

type pane struct {
	t           *tab
	s           *app.Session
	c           *connecting // source of the session events
	scr         *screen
	done        bool      // ssh exited; the pane waits for enter
	closing     bool      // closed by the user or on quit
	sync        bool      // receives the keys typed in any sync pane of its tab
	passthrough bool      // sends the prefix to this pane
	roams       bool      // has been a guest: its size may be another tab's
	missing     bool      // a restored pane whose saved host is gone, see hostGone
	text        []string  // a restored pane's saved lines, saved again as they are
	textAt      time.Time // when they were captured
	textShow    bool      // text not shown yet: written at the first relayout with the window's size
	st          paneStats
	gone        chan struct{}
	shown       chan struct{} // its tab was shown (capacity 1)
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

// Every paneOutputMsg draws the whole window, so output is taken in bursts:
// a shown pane's every outputDelay, a hidden tab's (its mark, its clipboard
// requests) every hiddenDelay or as soon as the tab is shown.
const (
	outputDelay = 10 * time.Millisecond
	hiddenDelay = 200 * time.Millisecond
)

func (p *pane) watch() tea.Cmd { return p.watchAfter(outputDelay) }

func (p *pane) watchAfter(d time.Duration) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-p.scr.changed:
		case <-p.gone:
			return nil
		}
		select {
		case <-time.After(d):
		case <-p.shown:
		}
		return paneOutputMsg{p}
	}
}

func (p *pane) label() string { return p.s.Label() }

// ok: the session exited successfully (login succeeded, command exit 0).
func (p *pane) ok() bool { return p.s.Result.Authed && p.s.Result.Code == 0 }

// panes are in order left to right, top to bottom.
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

// tile arranges the own panes of t in a grid, the guests as the right
// column.
func (t *tab) tile() {
	own, gs := t.own(), t.guests()
	if len(own) == 0 {
		return
	}
	cols := int(math.Ceil(math.Sqrt(float64(len(own)))))
	var rows []*node
	for i := 0; i < len(own); i += cols {
		rows = append(rows, chain(own[i:min(i+cols, len(own))], true))
	}
	t.root = chainNodes(rows)
	if len(gs) == 0 {
		return
	}
	g := chain(gs, false)
	r := &node{wide: true, ratio: 1 - guestShare, a: t.root, b: g}
	t.root.parent, g.parent = r, r
	t.root = r
}

func chainNodes(ns []*node) *node {
	if len(ns) == 1 {
		return ns[0]
	}
	n := &node{ratio: 1 / float64(len(ns)), a: ns[0], b: chainNodes(ns[1:])}
	n.a.parent, n.b.parent = n, n
	return n
}

// layout gives every pane its area inside r and calls border for the
// border between the two sides of each split (nil: not needed).
func (n *node) layout(r rect, out map[*pane]rect, border func(rect)) {
	if n == nil {
		return
	}
	if n.p != nil {
		out[n.p] = r
		return
	}
	a, sep, b := n.parts(r)
	n.a.layout(a, out, border)
	n.b.layout(b, out, border)
	if border != nil {
		border(sep)
	}
}

// parts divides r between the sides a and b of the split n and the border
// between them, leaving both sides room for their panes when r has it.
func (n *node) parts(r rect) (a, sep, b rect) {
	size := r.h
	if n.wide {
		size = r.w
	}
	lo, hi := n.a.least(n.wide), size-1-n.b.least(n.wide)
	if lo > hi {
		lo, hi = 1, max(1, size-2)
	}
	at := max(lo, min(hi, int(float64(size-1)*n.ratio+0.5)))
	if n.wide {
		return rect{r.x, r.y, at, r.h}, rect{r.x + at, r.y, 1, r.h}, rect{r.x + at + 1, r.y, max(1, r.w-at-1), r.h}
	}
	return rect{r.x, r.y, r.w, at}, rect{r.x, r.y + at, r.w, 1}, rect{r.x, r.y + at + 1, r.w, max(1, r.h-at-1)}
}

func (n *node) splits(r rect, f func(*node, rect)) {
	if n == nil || n.p != nil {
		return
	}
	f(n, r)
	a, _, b := n.parts(r)
	n.a.splits(a, f)
	n.b.splits(b, f)
}

// least is the fewest cells across (wide) or down the tree needs: a cell
// for every pane and border that way.
func (n *node) least(wide bool) int {
	switch {
	case n == nil:
		return 0
	case n.p != nil:
		return 1
	case n.wide == wide:
		return n.a.least(wide) + 1 + n.b.least(wide)
	}
	return max(n.a.least(wide), n.b.least(wide))
}

// moveBorder puts the border of the split n with the area r at cell at from
// the start of r, leaving both sides room for their panes.
func (n *node) moveBorder(r rect, at int) {
	size := r.h
	if n.wide {
		size = r.w
	}
	lo, hi := n.a.least(n.wide), size-1-n.b.least(n.wide)
	if lo > hi {
		return
	}
	n.ratio = float64(max(lo, min(hi, at))) / float64(size-1)
}

// border is the cell of the border of the split n with the area r, counted
// from the start of r.
func (n *node) border(r rect) int {
	_, sep, _ := n.parts(r)
	if n.wide {
		return sep.x - r.x
	}
	return sep.y - r.y
}

// splitArea finds the area of the split n of t; false: n is not in the tree.
func (m *model) splitArea(t *tab, n *node) (rect, bool) {
	w, h := m.sessionSize()
	var out rect
	ok := false
	t.root.splits(rect{0, 0, w, h}, func(s *node, r rect) {
		if s == n {
			out, ok = r, true
		}
	})
	return out, ok
}

// resize is a prefix key that moves a border of the focused pane, as tmux's
// resize-pane: ctrl+arrow by a cell, alt+arrow and H J K L by five.
type resize struct {
	dir string
	n   int
}

var resizeKeys = map[string]resize{
	"ctrl+left": {"left", 1}, "ctrl+down": {"down", 1}, "ctrl+up": {"up", 1}, "ctrl+right": {"right", 1},
	"alt+left": {"left", 5}, "alt+down": {"down", 5}, "alt+up": {"up", 5}, "alt+right": {"right", 5},
	"H": {"left", 5}, "J": {"down", 5}, "K": {"up", 5}, "L": {"right", 5},
}

// resizes are the resize keys at the start of k and the rest of it, nil if
// k does not start with one. Letters typed quickly come as one key (HHx).
func resizes(k tea.KeyMsg) (rs []resize, rest []rune) {
	if rz, ok := resizeKeys[k.String()]; ok {
		return []resize{rz}, nil
	}
	if k.Type != tea.KeyRunes || k.Alt || k.Paste {
		return nil, nil
	}
	for i, r := range k.Runes {
		rz, ok := resizeKeys[string(r)]
		if !ok {
			return rs, k.Runes[i:]
		}
		rs = append(rs, rz)
	}
	return rs, nil
}

// resizeKey runs the resize keys rs on t and starts the time during which
// more need no prefix.
func (m *model) resizeKey(t *tab, rs []resize) {
	if t == nil || t.root.p != nil {
		m.setSlip("resizing needs panes: split with " + m.prefixHint() + " % or " + m.prefixHint() + " \"")
		return
	}
	for _, rz := range rs {
		m.resizePane(t, rz)
	}
	m.repeatTill = time.Now().Add(resizeRepeat)
}

// resizeRepeat is how long after a resize key the next one needs no prefix,
// as tmux's repeat-time.
const resizeRepeat = 500 * time.Millisecond

// resizePane moves the border of the nearest split of the focused pane that
// parts panes across dir by n cells in dir, like tmux's resize-pane, and
// leaves the zoom. It reports false when no split parts panes that way.
func (m *model) resizePane(t *tab, rz resize) bool {
	wide := rz.dir == "left" || rz.dir == "right"
	n := rz.n
	if rz.dir == "left" || rz.dir == "up" {
		n = -n
	}
	var sp *node
	for x := t.root.find(t.focus); x != nil && x.parent != nil; x = x.parent {
		if x.parent.wide == wide {
			sp = x.parent
			break
		}
	}
	if sp == nil {
		return false
	}
	m.hold = nil
	t.zoom = false
	if r, ok := m.splitArea(t, sp); ok {
		sp.moveBorder(r, sp.border(r)+n)
	}
	m.resizePanes(t)
	return true
}

// borderDrag is a border of tab t that the held left button moves: the one
// of the split n while it still parts a and b.
type borderDrag struct {
	t    *tab
	n    *node
	a, b *node
}

func (m *model) borderAt(t *tab, x, y int) *node {
	if !t.multi() {
		return nil
	}
	w, h := m.sessionSize()
	var out *node
	t.root.splits(rect{0, 0, w, h}, func(s *node, r rect) {
		if _, c, _ := s.parts(r); x >= c.x && x < c.x+c.w && y >= c.y && y < c.y+c.h {
			out = s
		}
	})
	return out
}

// dragBorder moves the border of a drag to the cell x, y. A pane closed
// meanwhile may have put another split in the place of n: it is left alone.
func (m *model) dragBorder(d *borderDrag, x, y int) {
	if m.tab() != d.t || !d.t.multi() || m.ov != nil || d.n.a != d.a || d.n.b != d.b {
		return
	}
	r, ok := m.splitArea(d.t, d.n)
	if !ok {
		return
	}
	at := y - r.y
	if d.n.wide {
		at = x - r.x
	}
	if at == d.n.border(r) {
		return
	}
	m.hold = nil
	d.n.moveBorder(r, at)
	m.resizePanes(d.t)
}

// areas maps the visible panes of t to their areas below the tab bar.
func (m *model) areas(t *tab) map[*pane]rect {
	w, h := m.sessionSize()
	out := map[*pane]rect{}
	if t.zoom && t.focus != nil {
		out[t.focus] = rect{0, 0, w, h}
		return out
	}
	t.root.layout(rect{0, 0, w, h}, out, nil)
	return out
}

func (t *tab) multi() bool { return !t.zoom && t.root != nil && t.root.p == nil }

// relayout sizes the panes of t to their areas and, when that resizes live
// panes on screen, holds the frame until they have redrawn (see hold).
func (m *model) relayout(t *tab) bool {
	if rs := m.resizePanes(t); len(rs) > 0 && t == m.tab() {
		m.holdFrame(rs)
		return true
	}
	return false
}

// resizePanes sizes the panes of t to their areas and returns the live ones
// whose size changed; a pane on screen in another tab keeps the size it has
// there. Dragging a border and resizing the window call it directly: a held
// frame would make them lag.
func (m *model) resizePanes(t *tab) []*pane {
	var resized []*pane
	var shown map[*pane]rect
	if cur := m.tab(); cur != nil && cur != t {
		shown = m.areas(cur)
	}
	for p, c := range m.areas(t) {
		if _, ok := shown[p]; ok {
			continue
		}
		if w, h := p.scr.size(); !p.done && (w != c.w || h != c.h) {
			resized = append(resized, p)
		}
		p.scr.resize(c.w, c.h)
		if p.textShow && m.sized {
			p.textShow = false
			_, _ = p.scr.Write(savedText(p.text, p.textAt))
		}
		if !p.done {
			p.s.Resize(c.h, c.w)
		}
	}
	return resized
}

// render draws the tree of t into exactly w×h cells.
func (m *model) render(t *tab) []string {
	w, h := m.sessionSize()
	if t.zoom && t.focus != nil {
		return m.renderPane(t, t.focus, w, h)
	}
	if t.root.p != nil {
		return m.renderPane(t, t.root.p, w, h)
	}
	own := make([][]*pane, h)
	edge := make([][]bool, h)
	for y := range h {
		own[y], edge[y] = make([]*pane, w), make([]bool, w)
	}
	ar := map[*pane]rect{}
	t.root.layout(rect{0, 0, w, h}, ar, func(r rect) {
		for y := max(0, r.y); y < min(h, r.y+r.h); y++ {
			for x := max(0, r.x); x < min(w, r.x+r.w); x++ {
				edge[y][x] = true
			}
		}
	})
	lines := map[*pane][]string{}
	for p, r := range ar {
		lines[p] = m.renderPane(t, p, r.w, r.h)
		for y := max(0, r.y); y < min(h, r.y+r.h); y++ {
			for x := max(0, r.x); x < min(w, r.x+r.w); x++ {
				own[y][x] = p
			}
		}
	}
	f, focused := ar[t.focus]
	out := make([]string, h)
	var b strings.Builder
	lit := func(x, y int) bool {
		return focused && x >= f.x-1 && x <= f.x+f.w && y >= f.y-1 && y <= f.y+f.h
	}
	shared := m.sharedArea(ar)
	kind := func(x, y int) int {
		switch {
		case shared(x, y):
			return 2
		case lit(x, y):
			return 1
		}
		return 0
	}
	for y := range h {
		b.Reset()
		for x := 0; x < w; {
			if p := own[y][x]; p != nil {
				r := ar[p]
				b.WriteString(lines[p][y-r.y])
				x += r.w
				continue
			}
			start, k := x, kind(x, y)
			for x < w && own[y][x] == nil && kind(x, y) == k {
				x++
			}
			run := borderRun(edge, start, x, y)
			switch k {
			case 2:
				b.WriteString(stBorderShare.Render(run))
			case 1:
				b.WriteString(stBorderOn.Render(run))
			default:
				b.WriteString(stBorder.Render(run))
			}
		}
		out[y] = b.String()
	}
	return out
}

func borderRun(edge [][]bool, start, end, y int) string {
	if end == start+1 {
		return borderRune(edge, start, y)
	}
	var b strings.Builder
	b.Grow((end - start) * len("─"))
	for x := start; x < end; x++ {
		b.WriteString(borderRune(edge, x, y))
	}
	return b.String()
}

// borderRune joins the border cell x, y to its neighbours: │ ─ ┼ ├ ┤ ┬ ┴.
func borderRune(edge [][]bool, x, y int) string {
	at := func(x, y int) bool { return y >= 0 && y < len(edge) && x >= 0 && x < len(edge[y]) && edge[y][x] }
	up, down, left, right := at(x, y-1), at(x, y+1), at(x-1, y), at(x+1, y)
	switch {
	case up && down && left && right:
		return "┼"
	case up && down && right:
		return "├"
	case up && down && left:
		return "┤"
	case left && right && down:
		return "┬"
	case left && right && up:
		return "┴"
	case left || right:
		return "─"
	}
	return "│"
}

func (m *model) renderPane(t *tab, p *pane, w, h int) []string {
	focus := p == t.focus
	out := make([]string, h)
	if p.done {
		p.scr.reserveStatus()
	}
	lines := p.scr.lines(focus && !p.done && !m.prefix && m.ov == nil)
	for i := 0; i < h; i++ {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		out[i] = pad(l, w)
	}
	if p.showStatus(h) {
		r := p.s.Result
		msg := fmt.Sprintf("%s: exit %d", p.label(), r.Code)
		keys := " · r reconnect · enter close "
		switch {
		case p.missing:
			msg = p.label() + ": host not found"
		case p.s.Restored():
			msg = p.label() + ": not connected"
		case r.Lost():
			msg = lostMsg(p.label(), r)
		case !r.Authed && r.LastLine != "":
			msg = p.label() + ": " + r.LastLine
		}
		msg = " " + msg + keys
		out[len(out)-1] = stSel.Render(pad(msg, w))
	}
	return out
}

func (p *pane) showStatus(h int) bool {
	if p.done && h == 1 {
		on, _, _, _ := p.scr.scrollPos()
		return !on
	}
	return p.done && h > 0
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

const doubleClick = 400 * time.Millisecond

// dragScroll is how often a drag held above or below its pane scrolls it;
// terminals report no motion while the mouse stands still.
const dragScroll = 50 * time.Millisecond

type point struct{ x, y int }

// dragTickMsg scrolls the pane of the drag once more, if gen is still the
// current run of ticks.
type dragTickMsg struct{ gen int }

type copiedMsg struct {
	n     int
	err   error
	label string
}

// pointer handles a mouse report. A press on a pane focuses it and starts
// a selection of its text there; a drag extends it, scrolling the pane's
// history past its top or bottom edge, and the release copies it and drops
// the highlight. Two and three quick clicks select and copy a word and a
// line. A drag from a border between panes moves it. Elsewhere a press
// moves the host cursor, and a release without a drag clicks a tab, a menu
// item or (twice) a host.
func (m *model) pointer(e tea.MouseMsg) tea.Cmd {
	if e.Action == tea.MouseActionPress && !tea.MouseEvent(e).IsWheel() {
		m.mouseDrag = nil // a release may have been lost outside the terminal
		m.down = nil
		m.border = nil
		m.repeatTill = time.Time{}
	}
	if d := m.border; d != nil {
		switch {
		case e.Action == tea.MouseActionMotion && e.Button == tea.MouseButtonLeft:
			m.dragBorder(d, e.X, e.Y-1)
			return nil
		case e.Action == tea.MouseActionRelease:
			m.dragBorder(d, e.X, e.Y-1)
			m.border = nil
			return nil
		}
		m.border = nil // its release was lost
	}
	if e.Action == tea.MouseActionPress && e.Button == tea.MouseButtonLeft && m.ov == nil {
		if t := m.tab(); t != nil {
			if n := m.borderAt(t, e.X, e.Y-1); n != nil {
				done := m.endDrag()
				m.clearSel()
				m.border = &borderDrag{t, n, n.a, n.b}
				return done
			}
		}
	}
	if p := m.mouseDrag; p != nil && (e.Action == tea.MouseActionMotion || e.Action == tea.MouseActionRelease) {
		if e.Button == tea.MouseButtonNone && e.Action == tea.MouseActionRelease {
			e.Button = m.mouseButton
		}
		if e.Action == tea.MouseActionRelease {
			m.mouseDrag = nil
		}
		if t := m.tab(); t != nil && m.ov == nil && !e.Alt && p.scr.mouseOn() {
			if c, ok := m.areas(t)[p]; ok && c.w > 0 && c.h > 0 {
				if on, _, _, _ := p.scr.scrollPos(); !on {
					p.scr.sendMouse(e, max(0, min(c.w-1, e.X-c.x)), max(0, min(c.h-1, e.Y-1-c.y)))
				}
			}
		}
		return nil
	}
	if (m.drag == nil || e.Action == tea.MouseActionPress && !tea.MouseEvent(e).IsWheel()) && m.down == nil && m.ov == nil && !e.Alt {
		if t := m.tab(); t != nil {
			if p := m.paneAt(t, e.X, e.Y-1); p != nil && !p.done && p.scr.mouseOn() {
				if on, _, _, _ := p.scr.scrollPos(); !on {
					c := m.areas(t)[p]
					var done tea.Cmd
					if e.Action == tea.MouseActionPress && !tea.MouseEvent(e).IsWheel() {
						done = m.endDrag()
						t.focus = p
						m.mouseDrag, m.mouseButton = p, e.Button
						m.clearSel()
					}
					p.scr.sendMouse(e, e.X-c.x, e.Y-1-c.y)
					return done
				}
			}
		}
	}
	switch {
	case e.Action == tea.MouseActionRelease:
		if d := m.down; d != nil {
			m.down = nil
			return m.release(d.x, d.y)
		}
		done := m.endDrag()
		m.clearSel()
		return done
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
	m.clearSel()
	c := m.areas(t)[p]
	row, col := y-1-c.y, x-c.x // y-1: below the tab bar
	if row == c.h-1 && p.showStatus(c.h) {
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
		// the frame and an empty line; listView shows listHeight()+5 lines
		if row := y - 2; row >= 0 && row < m.listHeight()+4 && u.top+row < len(u.items) {
			h.item = u.top + row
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
		if u.items[h.item].run == nil {
			return nil
		}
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

func (m *model) paneAt(t *tab, x, y int) *pane {
	for p, r := range m.areas(t) {
		if x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h {
			return p
		}
	}
	return nil
}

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
		if d < bestD || (d == bestD && (o > bestO || o == bestO && before(r, ar[best]))) {
			best, bestD, bestO = p, d, o
		}
	}
	return best
}

// before: r is above s, or level with it and to the left.
func before(r, s rect) bool { return r.y < s.y || r.y == s.y && r.x < s.x }

func overlap(a, al, b, bl int) int { return min(a+al, b+bl) - max(a, b) }
