package tui

import (
	"strings"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// cells are the cells of line l, a line of the history or a row of the
// screen; nil once the line has left the history.
func (s *screen) cells(l int) uv.Line {
	if l >= s.added {
		y := l - s.added
		if y >= s.vt.Height() {
			return nil
		}
		line := make(uv.Line, s.vt.Width())
		for x := range line {
			if c := s.vt.CellAt(x, y); c != nil {
				line[x] = *c
			}
		}
		return line
	}
	if l < s.added-len(s.hist) {
		return nil
	}
	line := s.hist[(s.head+l-(s.added-len(s.hist)))%len(s.hist)].unpack()
	// x/vt trims the second half of a trailing wide cell in scrollback.
	if len(line) > 0 && line[len(line)-1].Width == 2 {
		line = append(line, uv.Cell{})
	}
	return line
}

// selBg is the background of selected cells, the grey of stSel.
const selBg = ansi.IndexedColor(238)

func (s *screen) mark(line uv.Line, l int) {
	c0, c1, ok := s.selCols(l)
	if !ok {
		return
	}
	for x := from(line, c0); x < len(line) && x <= c1; x++ {
		if cont(line, x) {
			continue
		}
		c := &line[x]
		if c.Content == "" {
			*c = uv.EmptyCell
		}
		if c.Style.Attrs&uv.AttrReverse != 0 {
			c.Style.Fg = selBg // a reversed cell shows its foreground as the background
		} else {
			c.Style.Bg = selBg
		}
	}
}

// lines renders the screen; with cursor the cursor cell has the cellMark. In
// scroll mode it shows history and screen from line top.
func (s *screen) lines(cursor bool) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, h := s.cols, s.viewRows()
	if s.scroll {
		return s.histLines(w, h)
	}
	live := s.liveTop()
	pos := s.vt.CursorPosition()
	pos.Y -= live - s.added
	pos.X = min(pos.X, w-1)
	cursor = cursor && !s.vt.CursorHidden()
	out := make([]string, h)
	line := make(uv.Line, w)
	for y := 0; y < h; y++ {
		s.drawLiveRow(line, live-s.added+y)
		s.prepareRow(line, live+y)
		if cursor && pos.Y == y && pos.X >= 0 && pos.X < w {
			s.markCursor(line, pos.X)
		}
		out[y] = renderRow(line)
	}
	return out
}

// Only unstyled padding can be omitted. A cursor mark, a link or a
// background on a blank cell still occupies its column.
func renderRow(line uv.Line) string {
	for len(line) > 0 {
		c := &line[len(line)-1]
		if !c.IsZero() && !c.Equal(&uv.EmptyCell) {
			break
		}
		line = line[:len(line)-1]
	}
	return line.Render()
}

// drawLiveRow reads emulator row y with s.mu held.
func (s *screen) drawLiveRow(line uv.Line, y int) {
	w := len(line)
	for x := 0; x < w; x++ {
		line[x] = uv.Cell{}
		if c := s.vt.CellAt(x, y); c != nil && x+c.Width <= w {
			line[x] = *c
		}
	}
}

// prepareRow runs with s.mu held, before inserting any cursor mark.
func (s *screen) prepareRow(line uv.Line, l int) {
	safeRow(line)
	s.mark(line, l)
}

// markCursor uses the cursor shape protected by s.mu, held by the caller.
func (s *screen) markCursor(line uv.Line, x int) {
	if cont(line, x) {
		line[x-1].Content = continuationMark(s.shape) + line[x-1].Content
		return
	}
	c := &line[x]
	if c.Content == "" {
		c.Content, c.Width = " ", 1
	}
	c.Content = cellMark(s.shape) + c.Content
}

// tail renders the last n lines of history and screen (the alternate one
// when shown), oldest first, for a snapshot: trailing blank rows of the
// screen dropped, trailing blank cells (of any style) trimmed, no cursor or
// selection.
func (s *screen) tail(n int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	render := func(line uv.Line) string {
		for len(line) > 0 && (line[len(line)-1].Content == "" || line[len(line)-1].Content == " ") {
			line = line[:len(line)-1]
		}
		safeRow(line)
		return line.Render()
	}
	var rows []string
	for y := range s.vt.Height() {
		rows = append(rows, render(s.cells(s.added+y)))
	}
	for len(rows) > 0 && rows[len(rows)-1] == "" {
		rows = rows[:len(rows)-1]
	}
	rows = rows[max(0, len(rows)-n):]
	k := min(len(s.hist), n-len(rows))
	out := make([]string, 0, k+len(rows))
	for l := s.added - k; l < s.added; l++ {
		out = append(out, render(s.cells(l)))
	}
	return append(out, rows...)
}

func (s *screen) histLines(w, h int) []string {
	s.clampTop()
	out := make([]string, h)
	line := make(uv.Line, w)
	for y := range h {
		i := s.top + y
		s.drawScrollRow(line, i)
		s.prepareRow(line, i)
		out[y] = renderRow(line)
	}
	return out
}

// drawScrollRow reads absolute line i from history or the live grid with s.mu held.
func (s *screen) drawScrollRow(line uv.Line, i int) {
	w := len(line)
	var src uv.Line
	if i < s.added {
		src = s.cells(i)
	}
	for x := range w {
		line[x] = uv.EmptyCell
		switch {
		case i >= s.added:
			if c := s.vt.CellAt(x, i-s.added); c != nil && x+c.Width <= w {
				line[x] = *c
			}
		case x < len(src):
			line[x] = src[x]
			if line[x].Width > 1 && x+line[x].Width > w { // clipped wide character
				line[x] = uv.EmptyCell
			}
		}
	}
}

// safeCell keeps a cell from acting on the real terminal: a control
// character (C0, DEL, C1 such as NEL, which moves the cursor down and
// scrolls the whole screen), a format character (bidi controls) or an
// unassigned code point, whose width terminals disagree on, shows as �.
// Private-use glyphs (Nerd Font icons), marks and the zero width joiner
// stay. A link with a control character is dropped.
func safeCell(c *uv.Cell) {
	safeText(c)
	if !c.Link.IsZero() {
		c.Link = safeLink(c.Link)
	}
}

func safeText(c *uv.Cell) {
	for _, r := range c.Content {
		if !unicode.IsGraphic(r) && r != ' ' && r != '\u200d' && !unicode.Is(unicode.Co, r) {
			c.Content = "\ufffd" + strings.Repeat(" ", max(0, c.Width-1))
			break
		}
	}
}
