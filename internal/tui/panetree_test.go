package tui

import "testing"

func TestBorderRune(t *testing.T) {
	for _, tc := range []struct {
		up, down, left, right bool
		want                  string
	}{
		{false, false, false, false, "│"},
		{false, false, false, true, "─"},
		{false, false, true, false, "─"},
		{false, false, true, true, "─"},
		{false, true, false, false, "│"},
		{false, true, false, true, "─"},
		{false, true, true, false, "─"},
		{false, true, true, true, "┬"},
		{true, false, false, false, "│"},
		{true, false, false, true, "─"},
		{true, false, true, false, "─"},
		{true, false, true, true, "┴"},
		{true, true, false, false, "│"},
		{true, true, false, true, "├"},
		{true, true, true, false, "┤"},
		{true, true, true, true, "┼"},
	} {
		edge := [][]bool{
			{false, tc.up, false},
			{tc.left, true, tc.right},
			{false, tc.down, false},
		}
		if got := borderRune(edge, 1, 1); got != tc.want {
			t.Errorf("neighbours %+v: got %q", tc, got)
		}
	}
}

func TestBorderEdgesAndRuns(t *testing.T) {
	edge := [][]bool{
		{false, true, false},
		{true, true, true},
		{false, true, false},
	}
	for _, tc := range []struct {
		x, y int
		want string
	}{
		{0, 1, "─"}, {2, 1, "─"}, {1, 0, "│"}, {1, 2, "│"},
		{-1, 1, "─"}, {3, 1, "─"}, {1, -1, "│"}, {1, 3, "│"},
		{-2, 1, "│"}, {4, 1, "│"},
	} {
		if got := borderRune(edge, tc.x, tc.y); got != tc.want {
			t.Errorf("(%d,%d): got %q, want %q", tc.x, tc.y, got, tc.want)
		}
	}
	if got := borderRun(edge, 1, 2, 1); got != "┼" {
		t.Errorf("one cell: %q", got)
	}
	if got := borderRun(edge, 0, 3, 1); got != "─┼─" {
		t.Errorf("three cells: %q", got)
	}
}

func TestEmptyPaneTree(t *testing.T) {
	tb := &tab{}
	if tb.root.least(true) != 0 || tb.root.least(false) != 0 {
		t.Fatal("empty tree needs space")
	}
	tb.tile()
	if tb.root != nil || len((&model{w: 20, h: 6}).areas(tb)) != 0 {
		t.Fatal("empty tab produced a layout")
	}
	p := &pane{}
	tb.split(nil, p, true)
	if tb.root == nil || *tb.root != (node{p: p}) || p.t != tb {
		t.Fatal("first pane is not the root leaf of its tab")
	}
	tb.remove(&pane{})
	if tb.root == nil || tb.root.p != p {
		t.Fatal("removing an absent pane changed the tree")
	}
}

func TestMoveBorderWithoutRoom(t *testing.T) {
	for _, wide := range []bool{true, false} {
		n := chain([]*pane{{}, {}, {}}, wide)
		area := rect{0, 0, 4, 4}
		n.moveBorder(area, 2)
		if n.ratio != 1.0/3 {
			t.Errorf("wide %v: ratio %v, want 1/3", wide, n.ratio)
		}
		if got := n.border(area); got != 1 {
			t.Errorf("wide %v: border at %d, want 1", wide, got)
		}
	}
}

func TestNeighbourOverlap(t *testing.T) {
	m := &model{w: 17, h: 18}
	for _, tc := range []struct {
		dir, away   string
		wide, first bool
	}{
		{"right", "left", true, true},
		{"left", "right", true, false},
		{"down", "up", false, true},
		{"up", "down", false, false},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			focus, first, last := &pane{}, &pane{}, &pane{}
			a, b := focus, first
			if !tc.first {
				a, b = b, a
			}
			tb := &tab{root: &node{p: a}, focus: focus}
			tb.split(a, b, tc.wide)
			tb.split(first, last, !tc.wide)
			if m.neighbour(tb, tc.dir) != first {
				t.Error("equal overlap did not pick the top or left pane")
			}
			tb.root.find(first).parent.ratio = 0.25
			if m.neighbour(tb, tc.dir) != last {
				t.Error("smaller overlap won")
			}
			if m.neighbour(tb, tc.away) != nil {
				t.Error("found a neighbour past the outer edge")
			}
			tb.focus = &pane{}
			if m.neighbour(tb, tc.dir) != nil {
				t.Error("found a neighbour for an absent pane")
			}
		})
	}
}
