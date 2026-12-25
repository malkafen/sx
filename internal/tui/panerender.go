package tui

import (
	"fmt"
	"strings"
)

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

// borderRunes is indexed by the neighbours that are borders: 1 up, 2 down, 4 left, 8 right.
var borderRunes = [16]string{
	"│", "│", "│", "│",
	"─", "─", "─", "┤",
	"─", "─", "─", "├",
	"─", "┴", "┬", "┼",
}

// borderRune joins the border cell x, y to its neighbours: │ ─ ┼ ├ ┤ ┬ ┴.
func borderRune(edge [][]bool, x, y int) string {
	at := func(x, y int) bool { return y >= 0 && y < len(edge) && x >= 0 && x < len(edge[y]) && edge[y][x] }
	mask := 0
	if at(x, y-1) {
		mask |= 1
	}
	if at(x, y+1) {
		mask |= 2
	}
	if at(x-1, y) {
		mask |= 4
	}
	if at(x+1, y) {
		mask |= 8
	}
	return borderRunes[mask]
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
