package tui

import "math"

// Panes: a tab is a binary tree of panes like in tmux. A split node puts
// a and b side by side (wide) or one above the other; ratio is the share of
// a. Borders as in tmux sit between the panes (a column between a and b
// side by side, a row between a above b); the border cells next to the
// focused pane are lit.

type node struct {
	p      *pane // leaf
	wide   bool  // a | b, otherwise a above b
	ratio  float64
	a, b   *node
	parent *node
}

type rect struct{ x, y, w, h int }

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

func (t *tab) multi() bool { return !t.zoom && t.root != nil && t.root.p == nil }
