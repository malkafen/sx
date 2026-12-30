package tui

import "github.com/charmbracelet/x/ansi"

type rowRange struct{ top, end, left, right int }

func (r rowRange) containsColumn(x int) bool {
	return x >= r.left && (r.right == 0 || x < r.right)
}

func (s *screen) wrapRegion() *rowRange {
	if s.vt.IsAltScreen() {
		return &s.regions[1]
	}
	return &s.regions[0]
}

func (s *screen) scrollRows() rowRange {
	r := *s.wrapRegion()
	if r.end == 0 {
		r.end = s.vt.Height()
	}
	return r
}

func (s *screen) registerRowMoves() {
	for _, cmd := range []int{'L', 'M', 'S', 'T'} {
		s.vt.RegisterCsiHandler(cmd, func(params ansi.Params) bool {
			n, _, _ := params.Param(0, 1)
			r := s.scrollRows()
			first := r.top
			if cmd == 'L' || cmd == 'M' {
				pos := s.vt.CursorPosition()
				if !r.containsColumn(pos.X) {
					return false
				}
				first = pos.Y
			}
			if cmd == 'M' || cmd == 'S' {
				n = -n
			}
			s.moveWraps(first, n)
			return false
		})
	}
	s.vt.RegisterCsiHandler('b', func(params ansi.Params) bool {
		n, _, _ := params.Param(0, 1)
		if n <= s.vt.Width() || !s.vt.IsAltScreen() && !s.activeShareMargins().horizontal {
			return false
		}
		s.repeat = n
		return true
	})
	s.vt.RegisterEscHandler('D', func() bool { s.indexWraps(false); return false })
	s.vt.RegisterEscHandler('M', func() bool { s.indexWraps(true); return false })
}

func (s *screen) indexWraps(reverse bool) {
	r := s.scrollRows()
	pos := s.vt.CursorPosition()
	if !r.containsColumn(pos.X) {
		return
	}
	if reverse && pos.Y == r.top {
		s.moveWraps(r.top, 1)
	} else if !reverse && pos.Y == r.end-1 {
		s.moveWraps(r.top, -1)
	}
}

func (s *screen) activeWraps() map[int]int {
	if s.vt.IsAltScreen() {
		return s.altWrap
	}
	return s.wrapped
}

// moveWraps mirrors x/vt's row rotation. Scrolling the top of a full-width
// region on the main screen sends the removed lines to scrollback instead.
func (s *screen) moveWraps(first, delta int) {
	r := s.scrollRows()
	if first < r.top || first >= r.end || delta == 0 {
		return
	}
	wraps := s.activeWraps()
	if len(wraps) == 0 && s.regionWrap == 0 {
		return
	}
	base := s.added + s.vt.ScrollbackLen()
	delta = max(first-r.end, min(delta, r.end-first))
	if s.activeShareMargins().horizontal {
		s.discardPartialWraps(wraps, base, first, r.end)
		return
	}
	if first == r.top && !s.vt.IsAltScreen() {
		if delta < 0 {
			s.scrollWraps(base, r, -delta, -1)
			return
		}
		s.regionWrap = 0
	}
	moveJoins(wraps, base+first, base+r.end, delta)
}

// Partial-width moves split rows. Their original joins are no longer reliable.
func (s *screen) discardPartialWraps(wraps map[int]int, base, first, end int) {
	if !s.vt.IsAltScreen() {
		s.regionWrap = 0
	}
	for y := first - 1; y < end; y++ {
		delete(wraps, base+y)
	}
}

func moveJoins(wraps map[int]int, start, end, delta int) {
	for i := range end - start {
		dst := start + i
		if delta > 0 {
			dst = end - 1 - i
		}
		src := dst - delta
		if src >= start && src < end-1 && wraps[src] != 0 {
			wraps[dst] = wraps[src]
		} else {
			delete(wraps, dst)
		}
	}
	delete(wraps, start-1)
	delete(wraps, end-1)
}

// Outside a restricted scroll region the rows stay on screen, but their
// absolute line numbers increase as the history grows.
func (s *screen) scrollWraps(base int, r rowRange, n, printFrom int) {
	if r.end < s.vt.Height() {
		moveJoins(s.wrapped, base+r.end, base+s.vt.Height()+n, n)
	}
	if r.top == 0 {
		return
	}
	removed := make([]int, n)
	for i := range removed {
		removed[i] = s.wrapped[base+r.top+i]
		if printFrom >= 0 && r.top+i >= printFrom {
			removed[i] = s.vt.Width()
		}
	}
	moveJoins(s.wrapped, base, base+r.top+n, n)
	// The header separates the last row sent to history from its
	// continuation until the next scroll sends that row to history too.
	if s.regionWrap != 0 {
		s.wrapped[base-1] = s.regionWrap
	}
	s.regionWrap = removed[n-1]
	for i, w := range removed[:n-1] {
		if w != 0 {
			s.wrapped[base+i] = w
		}
	}
}

func indexControl(b byte) bool {
	switch b {
	case ansi.LF, ansi.FF, ansi.VT, ansi.IND, ansi.RI:
		return true
	}
	return false
}

func (s *screen) writeRows(p []byte, top, y int, op shareOp) int {
	r := s.scrollRows()
	partial := s.activeShareMargins().horizontal
	if partial || s.vt.IsAltScreen() && (op == shareMove || op == shareRepeat) {
		moved := s.writeMovingText(p, partial)
		if moved == 0 {
			return top + y
		}
		wraps := s.wrapped
		if s.vt.IsAltScreen() {
			wraps = s.altWrap
		}
		s.wrapHeader(wraps, top, y, r.top)
		if partial {
			return top + r.end - 1
		}
		return top + max(r.top, y-moved)
	}
	_, _ = s.vt.Write(p)
	moved := s.added + s.vt.ScrollbackLen() - top
	if !s.activeShareMargins().vertical || moved <= 0 {
		return top + y
	}
	s.scrollWraps(top, r, moved, y)
	if r.top == 0 {
		return top + y
	}
	s.wrapHeader(s.wrapped, top+moved, y, r.top)
	return top + max(y, moved+r.top)
}

// Text above the scroll region stays joined within the fixed header only.
func (s *screen) wrapHeader(wraps map[int]int, top, first, end int) {
	for y := first; y < end-1; y++ {
		wraps[top+y] = s.vt.Width()
	}
}

// x/vt rotates whole rows on the alternate screen without exposing a
// scrollback count. Watch the last row's storage one row of text at a time.
func (s *screen) writeMovingText(p []byte, partial bool) int {
	r := s.scrollRows()
	moved := 0
	for len(p) > 0 || s.repeat > 0 {
		var chunk []byte
		if s.repeat > 0 {
			// Replay long REP commands in chunks that can scroll at most one row.
			n := min(s.repeat, s.vt.Width())
			s.repeat -= n
			chunk = []byte(ansi.RepeatPreviousCharacter(n))
		} else {
			n := altChunk(p, max(1, s.vt.Width()-1))
			chunk, p = p[:n], p[n:]
		}
		if s.writeChunk(chunk, r, partial) {
			moved++
		}
	}
	if moved > 0 {
		s.moveWraps(r.top, -moved)
	}
	return moved
}

func (s *screen) writeChunk(p []byte, r rowRange, partial bool) bool {
	if partial && s.vt.CursorPosition().Y == r.end-1 {
		return s.writeBottom(p, r.top)
	}
	last := s.vt.CellAt(0, r.end-1)
	_, _ = s.vt.Write(p)
	return last != s.vt.CellAt(0, r.end-1)
}

// A partial scroll copies cells in place. During a write confined to the
// bottom row, only a scroll can mark the region's first row as touched.
func (s *screen) writeBottom(p []byte, first int) bool {
	rows := s.vt.Touched()
	if first >= len(rows) || rows[first] == nil {
		_, _ = s.vt.Write(p)
		rows = s.vt.Touched()
		return first < len(rows) && rows[first] != nil
	}
	prev := rows[first]
	rows[first] = nil
	_, _ = s.vt.Write(p)
	rows = s.vt.Touched()
	if first >= len(rows) {
		return false
	}
	next := rows[first]
	rows[first] = prev
	if next == nil {
		return false
	}
	prev.FirstCell = min(prev.FirstCell, next.FirstCell)
	prev.LastCell = max(prev.LastCell, next.LastCell)
	return true
}

func altChunk(p []byte, limit int) int {
	if len(p) <= limit {
		return len(p)
	}
	n := 0
	for n < limit {
		if p[n] < 0x80 && p[n+1] < 0x80 {
			n++
			continue
		}
		g, _ := ansi.FirstGraphemeCluster(p[n:], ansi.GraphemeWidth)
		if n > 0 && n+len(g) > limit {
			break
		}
		n += max(1, len(g))
	}
	return n
}
