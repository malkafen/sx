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
	if !text || !s.mouse[ansi.ModeAutoWrap] || s.vt.Width() < 2 {
		s.edgeGlyph = nil
		s.writeCells(p, text, op, ground)
		return
	}
	if !ground {
		p = s.completeRunes(p)
	}
	if len(p) > 0 {
		s.writeClusters(p, op, ground)
	}
}

// A read can end between code points of one wide glyph. Extend the
// existing cell without consuming its pending wrap.
func (s *screen) extendWide(p []byte, ground bool) []byte {
	c, pos := s.edgeGlyph, s.vt.CursorPosition()
	if c == nil || c.Width != 2 || p[0] < utf8.RuneSelf || len(c.Content) >= inputBlock {
		return p
	}
	if c != s.vt.CellAt(pos.X-2, pos.Y) && c != s.vt.CellAt(s.vt.Width()-2, pos.Y) {
		return p
	}
	g, width := ansi.FirstGraphemeCluster(c.Content+string(p), ansi.GraphemeWidth)
	n := len(g) - len(c.Content)
	if n > 0 && width == 2 {
		c.Content = strings.Clone(g)
		p = p[n:]
		s.updateShared(sharePosition{s.added, pos.Y, s.vt.IsAltScreen()}, true, shareStable, ground && len(p) == 0)
	}
	return p
}

func (s *screen) writeClusters(p []byte, op shareOp, ground bool) {
	if p = s.extendWide(p, ground); len(p) == 0 {
		return
	}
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
	if start < len(p) {
		s.edgeGlyph = nil
		s.writeCells(p[start:], true, op, ground)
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
	s.edgeGlyph = s.vt.CellAt(x, s.vt.CursorPosition().Y)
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
