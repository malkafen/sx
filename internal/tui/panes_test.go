package tui

import "testing"

func TestPaneTree(t *testing.T) {
	m := &model{w: 81, h: 22} // panes get 81×21 below the tab bar
	p1, p2, p3 := &pane{}, &pane{}, &pane{}
	tb := &tab{root: &node{p: p1}, focus: p1}
	tb.split(p1, p2, true)
	tb.split(p2, p3, false)
	ar := m.areas(tb)
	if ar[p1] != (rect{0, 0, 40, 21}) || ar[p2] != (rect{41, 0, 40, 11}) || ar[p3] != (rect{41, 11, 40, 10}) {
		t.Fatalf("split: %v", ar)
	}
	if got := m.neighbour(tb, "right"); got != p2 {
		t.Fatal("right of p1 is p2 (top first on a tie)")
	}
	tb.focus = p3
	if m.neighbour(tb, "up") != p2 || m.neighbour(tb, "left") != p1 || m.neighbour(tb, "down") != nil {
		t.Fatal("neighbours of p3")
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
	if ar[p1] != (rect{0, 0, 40, 11}) || ar[p3] != (rect{41, 0, 40, 11}) || ar[p4] != (rect{0, 11, 40, 10}) || ar[p5] != (rect{41, 11, 40, 10}) {
		t.Fatalf("tile: %v", ar)
	}

	tb.zoom, tb.focus = true, p5
	if ar = m.areas(tb); len(ar) != 1 || ar[p5] != (rect{0, 0, 81, 21}) || tb.titled() {
		t.Fatalf("zoom: %v", ar)
	}

	for _, p := range []*pane{p1, p3, p4, p5} {
		tb.remove(p)
	}
	if tb.root != nil {
		t.Fatal("empty tab keeps a tree")
	}
}
