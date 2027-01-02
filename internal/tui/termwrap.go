package tui

import (
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// x/vt leaves the cursor in the last column both before and after writing it.
// Isolate the first character there to resolve a possible pending wrap.
func (s *screen) writeCells(p []byte, text bool, op shareOp, ground bool) {
	n := 0
	if op == shareRepeat {
		n, _ = s.scan.Param(0, 1)
	}
	if s.mayRewriteNextRow() {
		if text {
			p = s.splitEdge(p, op)
		} else if n > 1 {
			// Finish the original CSI without printing. Replay the repeats
			// through the same row and scroll tracking as ordinary output.
			s.splitREP = true
			_, _ = s.vt.Write(p)
			s.splitREP = false
			for n > 1 && s.atWrapEdge() {
				s.writeSpan([]byte(ansi.RepeatPreviousCharacter(1)), false, op, false, 1)
				n--
			}
			p = []byte(ansi.RepeatPreviousCharacter(n))
		}
	}
	s.writeSpan(p, text, op, ground, n)
}

func (s *screen) mayRewriteNextRow() bool {
	return len(s.activeWraps()) > 0 && s.vt.Width() > 1 && s.mouse[ansi.ModeAutoWrap] && s.atWrapEdge()
}

func (s *screen) atWrapEdge() bool {
	pos := s.vt.CursorPosition()
	return pos.X == s.vt.Width()-1 && pos.Y+1 < s.vt.Height()
}

func (s *screen) splitEdge(p []byte, op shareOp) []byte {
	for len(p) > 1 && s.atWrapEdge() {
		g, _ := ansi.FirstGraphemeCluster(p, ansi.GraphemeWidth)
		if len(g) == 0 || len(g) == len(p) {
			break
		}
		s.writeSpan(g, true, op, false, 0)
		p = p[len(g):]
	}
	return p
}

func (s *screen) writeEditedRows(p []byte, top int, pos uv.Position, op shareOp, repeat int) {
	wraps := s.activeWraps()
	w := s.vt.Width()
	var buf [4]int
	edges := s.wrapEdges(buf[:0], pos, max(len(p), repeat))
	first := s.writeRows(p, top, pos.Y, op)
	end := s.vt.CursorPosition()
	last := s.added + s.vt.ScrollbackLen() + end.Y
	for l := first; l < last; l++ {
		wraps[l] = w
	}
	i := last - first
	if i < 0 || i >= len(edges) || edges[i] == 0 {
		return
	}
	edge := edges[i]
	if w == 1 || end.X >= edge || end.X == edge-1 && pos.X+printedWidth(p, repeat) >= i*w+edge {
		delete(wraps, last)
	}
}

// Save affected boundaries before writing can destroy a wide cell.
func (s *screen) wrapEdges(edges []int, pos uv.Position, n int) []int {
	if len(s.activeWraps()) == 0 {
		return edges
	}
	for y := pos.Y; y < s.vt.Height() && (y-pos.Y)*s.vt.Width() <= pos.X+n; y++ {
		edges = append(edges, s.wrapEdge(y))
	}
	return edges
}

func printedWidth(p []byte, repeat int) int {
	if repeat > 0 {
		return repeat
	}
	return max(1, ansi.StringWidth(string(p)))
}

// Overwriting the first cell of a wide glyph also erases its second cell.
func (s *screen) wrapEdge(y int) int {
	edge := s.activeWraps()[s.added+s.vt.ScrollbackLen()+y]
	if edge >= 2 {
		if c := s.vt.CellAt(edge-2, y); c != nil && c.Width == 2 {
			return edge - 1
		}
	}
	return edge
}

func (s *screen) eraseWraps(first, end int) {
	top := s.added + s.vt.ScrollbackLen()
	for y := first; y < end; y++ {
		delete(s.activeWraps(), top+y)
	}
}

func (s *screen) clipWraps() {
	for _, wraps := range []map[int]int{s.wrapped, s.altWrap} {
		for line, edge := range wraps {
			if line >= s.added && (line >= s.added+s.rows-1 || edge > s.cols) {
				delete(wraps, line)
			}
		}
	}
}
