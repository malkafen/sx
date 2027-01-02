package tui

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// writeRun keeps wide clusters at the right edge separate so x/vt cannot
// overwrite them before its pending wrap has been set.
func (s *screen) writeRun(p []byte, text bool, op shareOp, ground bool) {
	if len(p) == 0 {
		return
	}
	if len(s.runeTail) != 0 {
		p = append(s.runeTail, p...)
		s.runeTail = nil
	}
	if !text {
		s.lastGlyph = nil
		s.writeCells(p, text, op, ground)
		return
	}
	if !ground {
		p = s.completeRunes(p)
	}
	if len(p) > 0 {
		s.writeClusters(s.extendGlyph(p, ground), op, ground)
	}
}

// A read can end between code points of one glyph. Only a continuation
// with the same width can extend a cell without moving the cursor or
// consuming a pending wrap.
func (s *screen) extendGlyph(p []byte, ground bool) []byte {
	c := s.lastGlyph
	if c == nil || c.Width < 1 || p[0] < utf8.RuneSelf || len(c.Content) >= inputBlock {
		return p
	}
	g, width := ansi.FirstGraphemeCluster(c.Content+string(p), ansi.GraphemeWidth)
	n := len(g) - len(c.Content)
	if n > 0 && width == c.Width {
		c.Content = strings.Clone(g)
		p = p[n:]
		pos := sharePosition{s.added, s.vt.CursorPosition().Y, s.vt.IsAltScreen()}
		s.updateShared(pos, true, shareStable, ground && len(p) == 0)
	}
	return p
}

func (s *screen) writeClusters(p []byte, op shareOp, ground bool) {
	start, at := 0, 0
	for i := 0; i < len(p); {
		at = i
		if p[i] < utf8.RuneSelf && (i+1 == len(p) || p[i+1] < utf8.RuneSelf) {
			i++
			continue
		}
		g, width := ansi.FirstGraphemeCluster(p[at:], ansi.GraphemeWidth)
		i += max(1, len(g))
		if width != 2 || !s.nearWrap(at-start) {
			continue
		}
		s.writeCells(p[start:at], true, op, false)
		s.writeWide(g, op, ground && i == len(p))
		start = i
	}
	if start < len(p) {
		s.writeTail(p[start:], at-start, op, ground)
	}
}

func (s *screen) nearWrap(bytes int) bool {
	w := s.vt.Width()
	return w >= 2 && s.mouse[ansi.ModeAutoWrap] && s.vt.CursorPosition().X+bytes >= w-2
}

// At the right margin the cursor points to the final column both before
// and after printing it. Isolate the last glyph if it might reach that edge.
func (s *screen) writeTail(p []byte, last int, op shareOp, ground bool) {
	w := s.vt.Width()
	g := p[last:]
	if last > 0 && s.vt.CursorPosition().X+len(p) >= w {
		s.writeCells(p[:last], true, op, false)
		p = g
	}
	before := s.vt.CursorPosition()
	right := s.vt.CellAt(w-1, before.Y)
	scrolled := s.writeLast(p, op, ground)
	after := s.vt.CursorPosition()
	if w == 1 {
		s.rememberLeft(1, after.Y, g)
		return
	}
	if !scrolled && before.X == w-1 && after.X == w-1 && right != nil &&
		right == s.vt.CellAt(w-1, after.Y) && right.Content == string(g) {
		s.lastGlyph = right
		return
	}
	s.rememberLeft(after.X, after.Y, g)
}

// In two columns a wrap can leave both the cursor and the last cell in
// place. A single-row scroll touches column zero even for a blank glyph.
func (s *screen) writeLast(p []byte, op shareOp, ground bool) bool {
	if s.vt.Width() != 2 || s.vt.Height() != 1 || !s.vt.IsAltScreen() {
		top := s.added + s.vt.ScrollbackLen()
		s.writeCells(p, true, op, ground)
		return top != s.added+s.vt.ScrollbackLen()
	}
	// Replacing either half of a wide cell erases both columns. Clear it
	// before watching for a scroll so that erase cannot count as one.
	if s.vt.CellAt(0, 0).Width == 2 {
		s.vt.SetCell(s.vt.CursorPosition().X, 0, nil)
	}
	if rows := s.vt.Touched(); len(rows) > 0 && rows[0] != nil {
		row := rows[0]
		first := row.FirstCell
		row.FirstCell = 1
		defer func() { row.FirstCell = min(first, row.FirstCell) }()
	}
	s.writeCells(p, true, op, ground)
	rows := s.vt.Touched()
	return len(rows) > 0 && rows[0] != nil && rows[0].FirstCell == 0
}

func (s *screen) rememberLeft(x, y int, glyph []byte) {
	c := s.vt.CellAt(x-1, y)
	if c != nil && c.IsZero() {
		c = s.vt.CellAt(x-2, y)
	}
	s.lastGlyph = nil
	if c != nil && c.Content == string(glyph) {
		s.lastGlyph = c
	}
}

// x/vt cannot decide the width of a rune split across ssh reads.
func (s *screen) completeRunes(p []byte) []byte {
	last := len(p) - 1
	for last > 0 && !utf8.RuneStart(p[last]) {
		last--
	}
	if utf8.FullRune(p[last:]) {
		return p
	}
	s.runeTail = append([]byte(nil), p[last:]...)
	return p[:last]
}

func (s *screen) writeWide(g []byte, op shareOp, ground bool) {
	w, pos := s.vt.Width(), s.vt.CursorPosition()
	if pos.X == w-1 {
		// A zero-width character consumes an existing pending wrap without
		// advancing the column. If it stays at the edge, it arms one instead.
		s.writeCells([]byte("\u200b"), true, op, false)
	}
	if s.vt.CursorPosition().X == w-1 {
		s.vt.SetCell(pos.X, pos.Y, nil)
		s.writeEarlyWrap(g, op, ground)
	} else {
		s.writeCells(g, true, op, ground)
	}
	x := s.vt.CursorPosition().X - 2
	if pos.X == w-2 || w == 2 {
		s.armWrap()
		x = w - 2
	}
	s.lastGlyph = s.vt.CellAt(x, s.vt.CursorPosition().Y)
}

func (s *screen) writeEarlyWrap(g []byte, op shareOp, ground bool) {
	y := s.vt.CursorPosition().Y
	row := s.vt.CellAt(0, y)
	top := s.added + s.vt.ScrollbackLen()
	s.writeCells(g, true, op, ground)
	end := s.added + s.vt.ScrollbackLen()
	last := s.vt.CursorPosition().Y
	// Outside the scrolling region an index at the bottom can leave both
	// the cursor row and the row's backing storage in place.
	if last == y && end == top && row == s.vt.CellAt(0, y) {
		return
	}
	s.activeWraps()[end+last-1] = s.vt.Width() - 1
}

// x/vt checks only the first column when deciding whether to wrap.
// Touch the last column to arm its wrap, then restore both cells.
func (s *screen) armWrap() {
	x, y := s.vt.Width()-2, s.vt.CursorPosition().Y
	if c := s.vt.CellAt(x, y); c != nil && c.Width == 2 {
		wide := *c
		_, _ = s.vt.WriteString("\u200b")
		s.vt.SetCell(x, y, &wide)
	}
}
