package tui

import "github.com/charmbracelet/x/ansi"

func (s *screen) clearWraps(mode int) {
	if s.vt.IsAltScreen() {
		clear(s.altWrap)
		return
	}
	if len(s.wrapped) == 0 {
		return
	}
	// ED 2 sends only nonempty rows to scrollback. ED 3 also discards
	// any rows that vt has not yet handed to keep.
	top := s.added + s.vt.ScrollbackLen()
	if mode == 3 {
		for l := s.added; l < top+s.vt.Height(); l++ {
			delete(s.wrapped, l)
		}
		return
	}
	next := top
	for y := range s.vt.Height() {
		w := s.wrapped[top+y]
		delete(s.wrapped, top+y)
		if !s.blankRow(y) {
			if w > 0 {
				s.wrapped[next] = w
			}
			next++
		}
	}
}

func (s *screen) blankRow(y int) bool {
	for x := range s.vt.Width() {
		if c := s.vt.CellAt(x, y); c != nil && c.Content != "" && c.Content != " " {
			return false
		}
	}
	return true
}

func (s *screen) resize(w, h int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w > 0 && h > 0 && (w != s.cols || h != s.rows) {
		s.cols, s.rows = w, h
		// vt.Resize discards clipped cells and clamps the cursor. Keep the
		// full grid until output needs the new margins, unless the program
		// redraws its own screen or requested resize reports.
		if s.finalRow == 0 && (s.vt.IsAltScreen() || s.mouse[ansi.ModeInBandResize] || w >= s.vt.Width() && h >= s.vt.Height()) {
			s.fitGrid()
		}
		s.anchored, s.sel = false, false
		s.bump()
	}
}

// After exit, the last output row matters even if the command moved the cursor.
func (s *screen) reserveStatus() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finalRow != 0 {
		return
	}
	bottom := s.scroll && s.top == s.liveTop()
	s.finalRow = s.vt.Height()
rows:
	for s.finalRow > 1 {
		for x := range s.vt.Width() {
			if c := s.vt.CellAt(x, s.finalRow-1); c != nil && c.Content != "" && c.Content != " " {
				break rows
			}
		}
		s.finalRow--
	}
	if bottom {
		s.top = s.liveTop()
	}
	s.bump()
}

func (s *screen) viewRows() int {
	if s.finalRow != 0 {
		return max(1, s.rows-1)
	}
	return s.rows
}

func (s *screen) liveTop() int {
	if s.finalRow != 0 {
		return s.added + max(0, s.finalRow-s.viewRows())
	}
	return s.added + max(0, min(s.vt.CursorPosition().Y+1, s.vt.Height())-s.rows)
}

func (s *screen) fitGrid() {
	if s.cols == s.vt.Width() && s.rows == s.vt.Height() {
		return
	}
	top := s.added
	alt := s.vt.IsAltScreen()
	n := s.liveTop() - s.added
	if n > 0 && !s.vt.IsAltScreen() {
		s.scrollGrid(n)
	}
	if s.cols < s.vt.Width() {
		s.clearClippedWideCells()
	}
	if s.rows < s.vt.Height() || s.cols < s.vt.Width() {
		s.clipWraps()
	}
	s.lastGlyph = nil
	s.vt.Resize(s.cols, s.rows)
	s.shareMargin = [2]shareMargins{}
	s.regions = [2]rowRange{}
	s.regionWrap = 0
	if len(s.shared) > 0 {
		s.updateShared(sharePosition{top: top, alt: alt}, false, shareMove, false)
	}
}

// scrollGrid moves the first n rows to history with s.mu held.
func (s *screen) scrollGrid(n int) {
	for y := range n {
		s.vt.Scrollback().Push(s.cells(s.added + y))
	}
	s.keep()
	for y := range s.rows {
		for x := range min(s.cols, s.vt.Width()) {
			if c := s.vt.CellAt(x, y+n); c != nil && c.Width > 0 {
				s.vt.SetCell(x, y, c)
			}
		}
	}
}

// clearClippedWideCells runs before vt.Resize with s.mu held.
func (s *screen) clearClippedWideCells() {
	for y := range min(s.rows, s.vt.Height()) {
		if c := s.vt.CellAt(s.cols-1, y); c != nil && c.Width > 1 {
			s.vt.SetCell(s.cols-1, y, nil)
		}
	}
}

func (s *screen) size() (w, h int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cols, s.rows
}
