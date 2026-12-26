package tui

import (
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
	if !text || !s.mouse[ansi.ModeAutoWrap] || s.vt.Width() < 2 ||
		ground && s.vt.CursorPosition().X+len(p) < s.vt.Width() {
		s.writeCells(p, text, op, ground)
		return
	}
	if !ground {
		p = s.completeRunes(p)
	}
	s.writeClusters(p, op, ground)
}

func (s *screen) writeClusters(p []byte, op shareOp, ground bool) {
	start := 0
	for i := 0; i < len(p); {
		if p[i] < utf8.RuneSelf && (i+1 == len(p) || p[i+1] < utf8.RuneSelf) {
			i++
			continue
		}
		at := i
		g, width := ansi.FirstGraphemeCluster(p[at:], ansi.GraphemeWidth)
		i += max(1, len(g))
		if width != 2 || s.vt.CursorPosition().X+(at-start) < s.vt.Width()-2 {
			continue
		}
		s.writeCells(p[start:at], true, op, false)
		s.writeWide(g, op, ground && i == len(p))
		start = i
	}
	s.writeCells(p[start:], true, op, ground)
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
	if pos.X == w-2 || w == 2 {
		s.armWrap()
	}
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
	wraps := s.wrapped
	if s.vt.IsAltScreen() {
		wraps = s.altWrap
	}
	wraps[end+last-1] = s.vt.Width() - 1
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
