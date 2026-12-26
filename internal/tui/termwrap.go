package tui

import (
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func (s *screen) splitEdge(p []byte, op shareOp) []byte {
	// At the right edge x/vt may still be waiting to wrap. Locate the
	// first cell before counting how much of the next row was replaced.
	for len(p) > 1 && s.vt.Width() > 1 && s.vt.CursorPosition().X == s.vt.Width()-1 {
		g, _ := ansi.FirstGraphemeCluster(p, ansi.GraphemeWidth)
		if len(g) == 0 || len(g) == len(p) {
			break
		}
		s.writeSpan(g, true, op, false)
		p = p[len(g):]
	}
	return p
}

// x/vt exposes no pending-wrap flag. The first repeat advances to
// the next row only if the previous write filled the last column.
func (s *screen) repeatAtEdge() {
	if s.edgeRepeat == 0 {
		return
	}
	before := s.vt.CursorPosition()
	top := s.vt.ScrollbackLen()
	_, _ = s.vt.WriteString(ansi.RepeatPreviousCharacter(1))
	after := s.vt.CursorPosition()
	s.repeatedWrap = s.repeatedWrap || before != after || top != s.vt.ScrollbackLen()
	_, _ = s.vt.WriteString(ansi.RepeatPreviousCharacter(s.edgeRepeat - 1))
	s.edgeRepeat = 0
}

// A write can erase both cells of a wide glyph. Save the edges of the
// rows it can reach before the emulator discards their original widths.
func (s *screen) wrapEdges(edges []int, pos uv.Position, n int, op shareOp) []int {
	if op == shareRepeat {
		n, _ = s.scan.Param(0, 1)
	}
	for y := pos.Y; y < s.vt.Height() && (y-pos.Y)*s.vt.Width() <= pos.X+max(1, n); y++ {
		edges = append(edges, s.wrapEdge(y))
	}
	return edges
}

// recordWraps starts at the absolute line before vt.Write with s.mu held.
func (s *screen) recordWraps(first, x int, edges []int, p []byte, op shareOp) {
	wrapped := s.wrapped
	if s.vt.IsAltScreen() {
		wrapped = s.altWrap
	}
	pos := s.vt.CursorPosition()
	last := s.added + s.vt.ScrollbackLen() + pos.Y
	edge := wrapped[last]
	if i := last - first; i >= 0 && i < len(edges) && edges[i] > 0 && edge > 0 {
		edge = edges[i]
	}
	if edge > 0 && s.overwroteWrap(edge, wrapped[last], (last-first)*s.vt.Width()+edge-x, p, op) {
		delete(wrapped, last)
	}
	for l := first; l < last; l++ {
		wrapped[l] = s.vt.Width()
	}
}

// The cursor stays in the last column both before and after writing it.
func (s *screen) overwroteWrap(edge, columns, remaining int, p []byte, op shareOp) bool {
	pos := s.vt.CursorPosition()
	if s.vt.Width() == 1 || edge > s.vt.Width() || pos.X >= edge {
		return true
	}
	if edge < columns {
		c := s.vt.CellAt(edge-1, pos.Y)
		return c == nil || c.Width != 2
	}
	if pos.X != edge-1 {
		return false
	}
	if op == shareRepeat {
		n, _ := s.scan.Param(0, 1)
		return max(1, n) >= remaining
	}
	// A split UTF-8 write can contain only the last byte of a wide cell.
	left := s.vt.CellAt(pos.X-1, pos.Y)
	return left != nil && left.Width == 2 || ansi.StringWidth(string(p)) >= remaining
}

func (s *screen) wrapEdge(y int) int {
	wraps := s.wrapped
	if s.vt.IsAltScreen() {
		wraps = s.altWrap
	}
	edge := wraps[s.added+s.vt.ScrollbackLen()+y]
	// Overwriting either half of a wide cell clears both columns.
	if edge >= 2 {
		if c := s.vt.CellAt(edge-2, y); c != nil && c.Width == 2 {
			return edge - 1
		}
	}
	return edge
}

func (s *screen) eraseWraps(first, end int) {
	wraps := s.wrapped
	if s.vt.IsAltScreen() {
		wraps = s.altWrap
	}
	top := s.added + s.vt.ScrollbackLen()
	for y := first; y < end; y++ {
		delete(wraps, top+y)
	}
}

// x/vt resizes both grids and discards the clipped cells.
func (s *screen) clipWraps() {
	for _, wraps := range []map[int]int{s.wrapped, s.altWrap} {
		for line, edge := range wraps {
			if line >= s.added && (line >= s.added+s.rows-1 || edge > s.cols) {
				delete(wraps, line)
			}
		}
	}
}
