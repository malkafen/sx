package tui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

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
		m.setSlip("resizing needs a split: " + m.prefixHint() + " % or \"")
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
		if m.sizePane(p, c) {
			resized = append(resized, p)
		}
	}
	return resized
}

// sizePane reports whether p is live and its size changed.
func (m *model) sizePane(p *pane, c rect) bool {
	w, h := p.scr.size()
	resized := !p.done && (w != c.w || h != c.h)
	p.scr.resize(c.w, c.h)
	if p.textShow && m.sized {
		p.textShow = false
		_, _ = p.scr.Write(savedText(p.text, p.textAt))
	}
	if !p.done {
		p.s.Resize(c.h, c.w)
	}
	return resized
}
