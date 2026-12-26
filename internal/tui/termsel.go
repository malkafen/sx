package tui

import (
	"math"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
)

// spot is a cell of a screen's text: a line number and a column.
type spot struct{ line, col int }

func (s *screen) viewLine(r int) int {
	r = max(0, min(s.viewRows()-1, r))
	if s.scroll {
		s.clampTop()
		return s.top + r
	}
	return s.liveTop() + r
}

// selStart anchors a selection at row r, column col of the view; it stays
// empty until selTo moves the head.
func (s *screen) selStart(r, col int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.anc = spot{s.viewLine(r), col}
	s.hd, s.anchored, s.sel = s.anc, true, false
}

func (s *screen) selTo(r, col int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.anchored {
		s.hd = spot{s.viewLine(r), col}
		s.sel = s.sel || s.hd != s.anc
	}
}

func (s *screen) selClear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.anchored, s.sel = false, false
}

func (s *screen) hasSel() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sel
}

// selWord selects the run of non-space cells at row r, column col of the
// view; it tells whether there was one.
func (s *screen) selWord(r, col int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.viewLine(r)
	cells := s.cells(l)
	if col < 0 || col >= len(cells) || blank(cells, col) {
		s.anchored, s.sel = false, false
		return false
	}
	a, b := col, col
	for a > 0 && !blank(cells, a-1) {
		a--
	}
	for b < len(cells)-1 && !blank(cells, b+1) {
		b++
	}
	s.anc, s.hd, s.anchored, s.sel = spot{l, a}, spot{l, b}, true, true
	return true
}

func (s *screen) selLine(r int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.viewLine(r)
	s.anc, s.hd, s.anchored, s.sel = spot{l, 0}, spot{l, max(0, len(s.cells(l))-1)}, true, true
}

// blank: cell x is a space or empty, not the right half of a wide character.
func blank(cells uv.Line, x int) bool {
	if c := cells[x]; c.Content != "" {
		return c.Content == " "
	}
	return !cont(cells, x)
}

// cont: cell x is covered by the wide character left of it.
func cont(cells uv.Line, x int) bool {
	return cells[x].IsZero() && x > 0 && cells[x-1].Width > 1
}

// from is where a selection starting at column c0 begins in cells: on the
// wide character whose right half c0 is.
func from(cells uv.Line, c0 int) int {
	x := max(0, c0)
	if x < len(cells) && cont(cells, x) {
		x--
	}
	return x
}

// selRange is the selection with a before b.
func (s *screen) selRange() (a, b spot) {
	a, b = s.anc, s.hd
	if b.line < a.line || b.line == a.line && b.col < a.col {
		a, b = b, a
	}
	return a, b
}

// selCols tells whether line l is selected and from which column to which,
// both included.
func (s *screen) selCols(l int) (c0, c1 int, ok bool) {
	if !s.sel {
		return 0, 0, false
	}
	a, b := s.selRange()
	if l < a.line || l > b.line {
		return 0, 0, false
	}
	c0, c1 = 0, math.MaxInt
	if l == a.line {
		c0 = a.col
	}
	if l == b.line {
		c1 = b.col
	}
	return c0, c1, true
}

// selText trims trailing spaces at hard line breaks and the end of a selection.
func (s *screen) selText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sel {
		return ""
	}
	a, b := s.selRange()
	var out strings.Builder
	for l := a.line; l <= b.line; l++ {
		c0, c1, _ := s.selCols(l)
		cells := s.cells(l)
		wrap, validWrap := s.selectionWrap(l, cells)
		if validWrap && l < b.line {
			c1 = wrap - 1
		}
		text := selectedText(cells, c0, c1)
		if l < b.line && validWrap {
			out.WriteString(text)
			// vt trims blank cells, including the trailing half of a wide cell.
			cols := len(cells)
			if cols > 0 && cells[cols-1].Width == 2 {
				cols++
			}
			if n := wrap - max(c0, cols); n > 0 {
				out.WriteString(strings.Repeat(" ", n))
			}
			continue
		}
		out.WriteString(strings.TrimRight(text, " "))
		if l < b.line {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// selectionWrap checks the stored wrap against the grid width with s.mu held.
func (s *screen) selectionWrap(l int, cells uv.Line) (int, bool) {
	wrap := s.wrapped[l]
	if s.vt.IsAltScreen() && l >= s.added {
		wrap = s.altWrap[l]
	}
	// A moved row can inherit an early wrap, but the skipped column
	// of a genuine early wrap is always blank.
	if wrap > 0 && wrap < len(cells) && !blank(cells, wrap) {
		return 0, false
	}
	return wrap, wrap > 0 && wrap <= s.vt.Width()
}

func selectedText(cells uv.Line, c0, c1 int) string {
	var t strings.Builder
	for x := from(cells, c0); x < len(cells) && x <= c1; x++ {
		switch c := cells[x]; {
		case cont(cells, x):
		case c.Content == "":
			t.WriteByte(' ')
		default:
			t.WriteString(c.Content)
		}
	}
	return t.String()
}
