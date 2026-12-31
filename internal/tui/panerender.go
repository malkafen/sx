package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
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
	g := paneGrid{w: w, h: h}
	g.own = make([][]*pane, h)
	g.edge = make([][]bool, h)
	for y := range h {
		g.own[y], g.edge[y] = make([]*pane, w), make([]bool, w)
	}
	g.areas = map[*pane]rect{}
	t.root.layout(rect{0, 0, w, h}, g.areas, g.markBorder)
	g.lines = map[*pane][]string{}
	for p, r := range g.areas {
		g.lines[p] = m.renderPane(t, p, r.w, r.h)
		g.markPane(p, r)
	}
	g.focus, g.focused = g.areas[t.focus]
	out := make([]string, h)
	g.shared = m.sharedArea(g.areas)
	g.draw(out)
	return out
}

type paneGrid struct {
	w, h    int
	own     [][]*pane
	edge    [][]bool
	areas   map[*pane]rect
	lines   map[*pane][]string
	focus   rect
	focused bool
	shared  func(x, y int) bool
}

func (g *paneGrid) markBorder(r rect) {
	for y := max(0, r.y); y < min(g.h, r.y+r.h); y++ {
		for x := max(0, r.x); x < min(g.w, r.x+r.w); x++ {
			g.edge[y][x] = true
		}
	}
}

func (g *paneGrid) markPane(p *pane, r rect) {
	for y := max(0, r.y); y < min(g.h, r.y+r.h); y++ {
		for x := max(0, r.x); x < min(g.w, r.x+r.w); x++ {
			g.own[y][x] = p
		}
	}
}

func (g *paneGrid) draw(out []string) {
	var b strings.Builder
	for y := range g.h {
		b.Reset()
		for x := 0; x < g.w; {
			if p := g.own[y][x]; p != nil {
				r := g.areas[p]
				b.WriteString(g.lines[p][y-r.y])
				x += r.w
				continue
			}
			start, k := x, g.kind(x, y)
			for x < g.w && g.own[y][x] == nil && g.kind(x, y) == k {
				x++
			}
			b.WriteString(k.render(borderRun(g.edge, start, x, y)))
		}
		out[y] = b.String()
	}
}

type borderKind int

const (
	plainBorder borderKind = iota
	litBorder
	sharedBorder
)

func (g *paneGrid) kind(x, y int) borderKind {
	if g.shared(x, y) {
		return sharedBorder
	}
	f := g.focus
	if g.focused && x >= f.x-1 && x <= f.x+f.w && y >= f.y-1 && y <= f.y+f.h {
		return litBorder
	}
	return plainBorder
}

func (k borderKind) render(run string) string {
	switch k {
	case sharedBorder:
		return stBorderShare.Render(run)
	case litBorder:
		return stBorderOn.Render(run)
	default:
		return stBorder.Render(run)
	}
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
		out[len(out)-1] = p.statusRow(w)
	}
	return out
}

type paneFailure struct{ message string }

func (p *pane) showFailure(msg string) tea.Cmd {
	// Each timer owns one notice so a late tick cannot clear a newer retry.
	f := &paneFailure{message: p.failureReason(msg)}
	p.failure = f
	return tea.Tick(statusTTL, func(time.Time) tea.Msg {
		return applyMsg(func(*model) tea.Cmd {
			f.message = ""
			return nil
		})
	})
}

const paneKeys = "r reconnect · enter close"

var stReconnect = reconnectStyle(profile)

func reconnectStyle(p colorprofile.Profile) lipgloss.Style {
	bg := lipgloss.Complete(p)(lipgloss.Color("1"), lipgloss.Color("52"), lipgloss.Color("#502830"))
	return stSel.Background(bg)
}

func (p *pane) statusRow(w int) string {
	const suffix = " · " + paneKeys + " "
	room := w - lipgloss.Width(suffix) - 1
	if room <= 0 {
		return stReconnect.Render(pad(paneKeys, w))
	}
	msg := p.label()
	if reason := p.finishedStatus(); reason != "" {
		msg += ": " + reason
	}
	if cut := lipgloss.Width(msg) - room; cut > 0 {
		msg = "…" + ansi.TruncateLeft(msg, cut+1, "")
	}
	return stReconnect.Render(pad(" "+msg+suffix, w))
}

func (p *pane) finishedStatus() string {
	r := p.s.Result
	switch {
	case p.failure != nil:
		return p.failure.message
	case p.missing:
		return "host not found"
	case p.s.Restored():
		return "not connected"
	case r.Lost() || !r.Authed:
		return p.failureReason(connectionFailure(r))
	}
	return fmt.Sprintf("exit %d", r.Code)
}

func (p *pane) showStatus(h int) bool {
	if p.done && h == 1 {
		return !p.scr.scrollPos().on
	}
	return p.done && h > 0
}
