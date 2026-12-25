package tui

import (
	"encoding/base64"
	"io"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"
	"github.com/charmbracelet/x/vt"
)

// histMax bounds the history of a screen, in lines.
const histMax = 1000

// screen is the virtual terminal of one ssh session: ssh output is drawn
// into a vt emulator, and keys are encoded for its current modes (cursor
// keys, bracketed paste) and sent back to ssh.
//
// Lines scrolled off the top of the main screen are moved from the
// emulator's scrollback into hist after every write. Lines are numbered in
// the order they were added: hist holds added-len(hist) … added-1, and row
// y of the screen is added+y. In scroll mode the view starts at line top,
// so new output does not move what is shown.
//
// A mouse selection runs from anc to hd in these line numbers, so it stays
// on its text when output arrives or the view scrolls.
type screen struct {
	mu        sync.Mutex
	vt        *vt.Emulator
	cols      int
	rows      int
	finalRow  int           // one-based last output row of a finished pane, zero while live
	q         chan []byte   // encoded input for ssh
	changed   chan struct{} // output arrived since the last wait (capacity 1)
	clipboard string        // latest remote clipboard text, guarded by mu
	clipAt    uint64        // its clipSeq, guarded by mu
	osc52     bool
	scan      ansi.Parser
	wrapped   map[int]int // absolute line to column where text wrapped
	altWrap   map[int]int
	hist      []histLine // ring, the oldest line at head once full
	head      int
	added     int
	scroll    bool
	top       int
	anchored  bool // a selection was started at anc
	sel       bool // the selection anc…hd is not empty
	anc, hd   spot
	wasAlt    bool // the alternate screen was shown after the last write
	shape     int  // cursor shape asked for by DECSCUSR, 0 the default
	mouse     map[ansi.Mode]bool
	seq       uint64        // from seqGen at the last change, see Wait
	wake      chan struct{} // closed at the next change; nil while nobody waits
	outAt     time.Time     // when output last arrived
	closed    bool

	shared      []*sharedScreen
	shareMargin [2]shareMargins
}

// seqGen numbers the changes of all screens, so a reconnected pane's new
// screen never repeats a number its old one gave.
var seqGen atomic.Uint64

// spot is a cell of a screen's text: a line number and a column.
type spot struct{ line, col int }

// newScreen starts reading the emulator's input at once: it answers
// terminal queries while ssh output is written, before connect is called.
func newScreen(w, h int) *screen {
	w, h = max(1, w), max(1, h)
	s := &screen{vt: vt.NewEmulator(w, h), cols: w, rows: h,
		q: make(chan []byte, 1024), changed: make(chan struct{}, 1), mouse: make(map[ansi.Mode]bool), osc52: true}
	s.wrapped, s.altWrap = make(map[int]int), make(map[int]int)
	s.scan.SetParamsSize(1)
	s.scan.SetDataSize(1)
	s.vt.SetCallbacks(vt.Callbacks{
		AltScreen: func(on bool) {
			clear(s.altWrap)
			for _, src := range s.shared {
				src.switchScreen(on)
			}
		},
		EnableMode:  func(m ansi.Mode) { s.mouse[m] = true },
		DisableMode: func(m ansi.Mode) { delete(s.mouse, m) },
	})
	s.vt.SetScrollbackSize(histMax)
	s.vt.RegisterOscHandler(52, func(data []byte) bool {
		if !s.osc52 {
			return true
		}
		parts := strings.SplitN(string(data), ";", 3)
		if len(parts) != 3 || parts[0] != "52" || parts[2] == "" || len(parts[2]) > base64.StdEncoding.EncodedLen(1<<20) {
			return true
		}
		for _, c := range parts[1] {
			if !strings.ContainsRune("cpsq01234567", c) {
				return true
			}
		}
		payload := parts[2] + strings.Repeat("=", (4-len(parts[2])%4)%4)
		b, err := base64.StdEncoding.Strict().DecodeString(payload)
		if err == nil && len(b) > 0 && len(b) <= 1<<20 {
			s.clipboard, s.clipAt = string(b), clipSeq.Add(1)
		}
		return true
	})
	s.vt.RegisterCsiHandler(ansi.Command(0, 0, 'J'), func(params ansi.Params) bool {
		if n, _, ok := params.Param(0, 0); ok && (n == 2 || n == 3) {
			s.clearWraps(n)
		}
		return false // the emulator clears the screen
	})
	s.vt.RegisterCsiHandler('K', func(ansi.Params) bool {
		line := s.added + s.vt.ScrollbackLen() + s.vt.CursorPosition().Y
		if s.vt.IsAltScreen() {
			delete(s.altWrap, line)
		} else {
			delete(s.wrapped, line)
		}
		return false
	})
	s.vt.RegisterCsiHandler('r', func(params ansi.Params) bool {
		top, _, _ := params.Param(0, 1)
		bottom, _, _ := params.Param(1, s.vt.Height())
		top = max(1, top)
		if bottom < 1 || bottom > s.vt.Height() {
			bottom = s.vt.Height()
		}
		if top < bottom {
			s.activeShareMargins().vertical = top != 1 || bottom != s.vt.Height()
		}
		return false
	})
	s.vt.RegisterCsiHandler('s', func(params ansi.Params) bool {
		if s.mouse[ansi.ModeLeftRightMargin] {
			left, _, _ := params.Param(0, 1)
			right, _, _ := params.Param(1, s.vt.Width())
			left = max(1, left)
			if right < 1 || right > s.vt.Width() {
				right = s.vt.Width()
			}
			if left < right {
				s.activeShareMargins().horizontal = left != 1 || right != s.vt.Width()
			}
		}
		return false
	})
	s.vt.RegisterEscHandler('c', func() bool {
		s.shareMargin = [2]shareMargins{}
		return false
	})
	s.vt.RegisterCsiHandler(ansi.Command(0, ' ', 'q'), func(params ansi.Params) bool {
		s.shape = 0
		if n, _, ok := params.Param(0, 0); ok && n <= 6 {
			s.shape = n
		}
		return false // the emulator keeps its own state too
	})
	go func() {
		defer close(s.q)
		buf := make([]byte, 4096)
		for {
			n, err := s.vt.Read(buf)
			if n > 0 {
				// never wait: the emulator writes its answers to terminal
				// queries while holding s.mu, and a flood of them (cat of
				// binary data) must not stop the TUI when ssh takes no input
				select {
				case s.q <- append([]byte(nil), buf[:n]...):
				default:
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return s
}

// emulating lets one screen at a time parse output, as tmux does with its
// single thread: a flood (cat /dev/urandom) in many panes takes one core,
// not one per pane, and the full pty makes the programs wait.
var emulating sync.Mutex

func (s *screen) Write(p []byte) (int, error) {
	emulating.Lock()
	defer emulating.Unlock()
	s.mu.Lock()
	s.finalRow = 0
	s.fitGrid()
	s.writeOutput(p)
	s.outAt = time.Now()
	s.keep()
	if alt := s.vt.IsAltScreen(); alt != s.wasAlt {
		s.wasAlt = alt
		s.anchored, s.sel = false, false
	}
	s.bump()
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
	return len(p), nil
}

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

// vt exposes no wrap flag. Only automatic wrapping can advance the cursor to
// another row within a run of printable text. Keep escape sequences and
// explicit line breaks separate, including sequences split across writes.
func (s *screen) writeOutput(p []byte) {
	start, text := 0, false
	ground := s.scan.State() == parser.GroundState
	for i, c := range p {
		prev := s.scan.State()
		printing := c >= ansi.SP && c < ansi.DEL && prev == parser.GroundState
		var action parser.Action
		if !printing {
			action = s.scan.Advance(c)
			printing = action == parser.PrintAction || s.scan.State() == parser.Utf8State
		}
		if printing != text {
			s.writeRun(p[start:i], text, shareStable, ground)
			start, text = i, printing
		}
		ground = s.scan.State() == parser.GroundState
		if action == parser.DispatchAction || action == parser.ExecuteAction {
			op := s.shareControl(prev, action, c)
			if len(s.shared) > 0 && op != shareStable {
				if op == shareIndex {
					s.writeRun(p[start:i], false, shareStable, prev == parser.GroundState)
					start = i
					op = shareBoundary
					if s.vt.CursorPosition().Y >= s.vt.Height()-1 {
						op = shareMove
					}
				}
				s.writeRun(p[start:i+1], text, op, ground)
				start = i + 1
			}
		}
	}
	s.writeRun(p[start:], text, shareStable, ground)
}

func (s *screen) writeRun(p []byte, text bool, op shareOp, ground bool) {
	if len(p) == 0 {
		return
	}
	if len(s.shared) > 0 || s.vt.ScrollbackLen() == histMax {
		s.keep()
	}
	top := s.added + s.vt.ScrollbackLen()
	pos, alt := s.vt.CursorPosition(), s.vt.IsAltScreen()
	margins := s.activeShareMargins()
	if text && len(s.shared) > 0 {
		remaining := s.vt.Width() - pos.X
		if alt && !margins.vertical {
			remaining += (s.vt.Height() - pos.Y - 1) * s.vt.Width()
		}
		if margins.horizontal || (alt || margins.vertical) && 2*len(p) >= remaining {
			op = shareMove
		}
	}
	_, _ = s.vt.Write(p)
	if len(s.shared) > 0 {
		// The main cursor can be outside the resized grid after leaving the
		// alternate screen. In that case its old position cannot locate writes.
		outside := pos.X < 0 || pos.X >= s.vt.Width() || pos.Y < 0 || pos.Y >= s.vt.Height()
		if op != shareRepeat && (outside || s.vt.ScrollbackLen() == histMax) {
			op = shareMove
		}
		s.updateShared(top, pos.Y, alt, text, op, ground)
	}
	if !text {
		return
	}
	wrapped := s.wrapped
	if alt {
		wrapped = s.altWrap
	}
	first := top + pos.Y
	last := s.added + s.vt.ScrollbackLen() + s.vt.CursorPosition().Y
	for l := first; l < last; l++ {
		wrapped[l] = s.vt.Width()
	}
	delete(wrapped, last)
}

// connect forwards keys and answers to terminal queries to w (ssh's pty).
func (s *screen) connect(w io.Writer) {
	go func() {
		for b := range s.q {
			_, _ = w.Write(b)
		}
	}()
}

// keep moves the lines the emulator scrolled off into hist. The emulator
// keeps the alternate screen's scrollback apart, so full-screen programs
// add nothing.
func (s *screen) keep() {
	sb := s.vt.Scrollback()
	n := sb.Len()
	for i := range n {
		if len(s.hist) < histMax {
			s.hist = append(s.hist, packLine(sb.Line(i)))
		} else {
			dropped := s.added + i - histMax
			delete(s.wrapped, dropped)
			for _, src := range s.shared {
				delete(src.private, dropped)
			}
			s.hist[s.head] = packLine(sb.Line(i))
			s.head = (s.head + 1) % histMax
		}
	}
	s.added += n
	if n > 0 {
		sb.Clear() // the lines now belong to hist
	}
}

func (s *screen) close() {
	_ = s.vt.Close()
	s.mu.Lock()
	s.hist, s.closed = nil, true
	s.bump()
	s.mu.Unlock()
}

// bump records a change for Wait; s.mu is held.
func (s *screen) bump() {
	s.seq = seqGen.Add(1)
	if s.wake != nil {
		close(s.wake)
		s.wake = nil
	}
}

// setScroll enters the scroll mode at the bottom or leaves it.
func (s *screen) setScroll(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if on != s.scroll {
		s.scroll, s.top = on, s.liveTop()
	}
}

// scrollBy moves the view of the scroll mode n lines back, or forward for
// a negative n.
func (s *screen) scrollBy(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.top -= n
	s.clampTop()
}

func (s *screen) clampTop() { s.top = max(s.added-len(s.hist), min(s.liveTop(), s.top)) }

// scrollPos tells whether the scroll mode is on, how many lines the view is
// above the live screen, the lines in history and the page size.
func (s *screen) scrollPos() (on bool, off, n, page int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clampTop()
	live := s.liveTop()
	return s.scroll, live - s.top, len(s.hist) + live - s.added, max(1, s.viewRows()-1)
}

func (s *screen) alt() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.vt.IsAltScreen()
}

func (s *screen) mouseOn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mouse[ansi.ModeMouseX10] || s.mouse[ansi.ModeMouseNormal] ||
		s.mouse[ansi.ModeMouseButtonEvent] || s.mouse[ansi.ModeMouseAnyEvent]
}

func (s *screen) sendMouse(e tea.MouseMsg, x, y int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.Action == tea.MouseActionMotion && !s.mouse[ansi.ModeMouseAnyEvent] &&
		(!s.mouse[ansi.ModeMouseButtonEvent] || e.Button == tea.MouseButtonNone) {
		return
	}
	if e.Action == tea.MouseActionRelease && s.mouse[ansi.ModeMouseX10] &&
		!s.mouse[ansi.ModeMouseNormal] && !s.mouse[ansi.ModeMouseButtonEvent] && !s.mouse[ansi.ModeMouseAnyEvent] {
		return
	}
	m := uv.Mouse{X: x, Y: y, Button: uv.MouseButton(e.Button)}
	if e.Action == tea.MouseActionRelease && !s.mouse[ansi.ModeMouseExtSgr] {
		m.Button = uv.MouseNone
	}
	if e.Shift {
		m.Mod |= uv.ModShift
	}
	if e.Alt {
		m.Mod |= uv.ModAlt
	}
	if e.Ctrl {
		m.Mod |= uv.ModCtrl
	}
	switch {
	case tea.MouseEvent(e).IsWheel():
		s.vt.SendMouse(vt.MouseWheel(m))
	case e.Action == tea.MouseActionPress:
		s.vt.SendMouse(vt.MouseClick(m))
	case e.Action == tea.MouseActionRelease:
		s.vt.SendMouse(vt.MouseRelease(m))
	case e.Action == tea.MouseActionMotion:
		s.vt.SendMouse(vt.MouseMotion(m))
	}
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
	if s.cols < s.vt.Width() {
		for y := range min(s.rows, s.vt.Height()) {
			if c := s.vt.CellAt(s.cols-1, y); c != nil && c.Width > 1 {
				s.vt.SetCell(s.cols-1, y, nil)
			}
		}
	}
	s.vt.Resize(s.cols, s.rows)
	s.shareMargin = [2]shareMargins{}
	if len(s.shared) > 0 {
		s.updateShared(top, 0, alt, false, shareMove, false)
	}
}

func (s *screen) focus(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if on {
		s.vt.Focus()
	} else {
		s.vt.Blur()
	}
}

// key sends a key press to ssh; it drops the selection.
func (s *screen) key(k tea.KeyMsg) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.anchored, s.sel = false, false
	switch {
	case k.Paste:
		s.vt.Paste(string(k.Runes))
		return
	case k.Type == tea.KeyRunes:
		t := string(k.Runes)
		if k.Alt {
			t = "\x1b" + t
		}
		s.vt.SendText(t)
		return
	case k.Type >= 0 && k.Type < 32 || k.Type == tea.KeyBackspace:
		t := string(rune(k.Type))
		if k.Alt {
			t = "\x1b" + t
		}
		s.vt.SendText(t)
		return
	}
	if e, ok := uvKeys[k.Type]; ok {
		if k.Alt {
			e.Mod |= uv.ModAlt
		}
		s.vt.SendKey(e)
	}
}

func (s *screen) send(t string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.anchored, s.sel = false, false
	s.vt.SendText(t)
}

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
	return s.hist[(s.head+l-(s.added-len(s.hist)))%len(s.hist)].unpack()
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
		wrap := s.wrapped[l]
		if s.vt.IsAltScreen() && l >= s.added {
			wrap = s.altWrap[l]
		}
		validWrap := wrap > 0 && wrap <= s.vt.Width()
		if validWrap && l < b.line {
			c1 = wrap - 1
		}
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
		if l < b.line && validWrap {
			out.WriteString(t.String())
			// vt trims blank cells when a row moves into scrollback.
			if n := wrap - max(c0, len(cells)); n > 0 {
				out.WriteString(strings.Repeat(" ", n))
			}
			continue
		}
		out.WriteString(strings.TrimRight(t.String(), " "))
		if l < b.line {
			out.WriteByte('\n')
		}
	}
	return out.String()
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
		for x := 0; x < w; x++ {
			line[x] = uv.Cell{}
			if c := s.vt.CellAt(x, live-s.added+y); c != nil && x+c.Width <= w {
				line[x] = *c
			}
		}
		for x := range line {
			safeCell(&line[x])
		}
		s.mark(line, live+y)
		if cursor && pos.Y == y && pos.X >= 0 && pos.X < w {
			c := &line[pos.X]
			if c.Content == "" {
				c.Content, c.Width = " ", 1
			}
			c.Content = cellMark(s.shape) + c.Content
		}
		out[y] = line.Render()
	}
	return out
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
		for x := range line {
			safeCell(&line[x])
		}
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

func (s *screen) lastOutput() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.outAt
}

func (s *screen) size() (w, h int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cols, s.rows
}

func (s *screen) histLines(w, h int) []string {
	s.clampTop()
	out := make([]string, h)
	line := make(uv.Line, w)
	for y := range h {
		i := s.top + y
		var src uv.Line
		if i < s.added {
			src = s.hist[(s.head+i-(s.added-len(s.hist)))%len(s.hist)].unpack()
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
		for x := range line {
			safeCell(&line[x])
		}
		s.mark(line, i)
		out[y] = line.Render()
	}
	return out
}

// safeCell keeps a cell from acting on the real terminal: a control
// character (C0, DEL, C1 such as NEL, which moves the cursor down and
// scrolls the whole screen), a format character (bidi controls) or an
// unassigned code point, whose width terminals disagree on, shows as �.
// Private-use glyphs (Nerd Font icons), marks and the zero width joiner
// stay. A link with a control character is dropped.
func safeCell(c *uv.Cell) {
	for _, r := range c.Content {
		if !unicode.IsGraphic(r) && r != ' ' && r != '\u200d' && !unicode.Is(unicode.Co, r) {
			c.Content = "\ufffd" + strings.Repeat(" ", max(0, c.Width-1))
			break
		}
	}
	if strings.ContainsFunc(c.Link.URL+c.Link.Params, unicode.IsControl) {
		c.Link = uv.Link{}
	}
}

// uvKeys maps the bubbletea keys that are not plain characters.
var uvKeys = map[tea.KeyType]uv.KeyPressEvent{
	tea.KeyUp:             {Code: uv.KeyUp},
	tea.KeyDown:           {Code: uv.KeyDown},
	tea.KeyRight:          {Code: uv.KeyRight},
	tea.KeyLeft:           {Code: uv.KeyLeft},
	tea.KeyShiftTab:       {Code: uv.KeyTab, Mod: uv.ModShift},
	tea.KeyHome:           {Code: uv.KeyHome},
	tea.KeyEnd:            {Code: uv.KeyEnd},
	tea.KeyPgUp:           {Code: uv.KeyPgUp},
	tea.KeyPgDown:         {Code: uv.KeyPgDown},
	tea.KeyCtrlPgUp:       {Code: uv.KeyPgUp, Mod: uv.ModCtrl},
	tea.KeyCtrlPgDown:     {Code: uv.KeyPgDown, Mod: uv.ModCtrl},
	tea.KeyDelete:         {Code: uv.KeyDelete},
	tea.KeyInsert:         {Code: uv.KeyInsert},
	tea.KeySpace:          {Code: uv.KeySpace, Text: " "},
	tea.KeyCtrlUp:         {Code: uv.KeyUp, Mod: uv.ModCtrl},
	tea.KeyCtrlDown:       {Code: uv.KeyDown, Mod: uv.ModCtrl},
	tea.KeyCtrlRight:      {Code: uv.KeyRight, Mod: uv.ModCtrl},
	tea.KeyCtrlLeft:       {Code: uv.KeyLeft, Mod: uv.ModCtrl},
	tea.KeyCtrlHome:       {Code: uv.KeyHome, Mod: uv.ModCtrl},
	tea.KeyCtrlEnd:        {Code: uv.KeyEnd, Mod: uv.ModCtrl},
	tea.KeyShiftUp:        {Code: uv.KeyUp, Mod: uv.ModShift},
	tea.KeyShiftDown:      {Code: uv.KeyDown, Mod: uv.ModShift},
	tea.KeyShiftRight:     {Code: uv.KeyRight, Mod: uv.ModShift},
	tea.KeyShiftLeft:      {Code: uv.KeyLeft, Mod: uv.ModShift},
	tea.KeyShiftHome:      {Code: uv.KeyHome, Mod: uv.ModShift},
	tea.KeyShiftEnd:       {Code: uv.KeyEnd, Mod: uv.ModShift},
	tea.KeyCtrlShiftUp:    {Code: uv.KeyUp, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyCtrlShiftDown:  {Code: uv.KeyDown, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyCtrlShiftLeft:  {Code: uv.KeyLeft, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyCtrlShiftRight: {Code: uv.KeyRight, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyCtrlShiftHome:  {Code: uv.KeyHome, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyCtrlShiftEnd:   {Code: uv.KeyEnd, Mod: uv.ModCtrl | uv.ModShift},
	tea.KeyF1:             {Code: uv.KeyF1},
	tea.KeyF2:             {Code: uv.KeyF2},
	tea.KeyF3:             {Code: uv.KeyF3},
	tea.KeyF4:             {Code: uv.KeyF4},
	tea.KeyF5:             {Code: uv.KeyF5},
	tea.KeyF6:             {Code: uv.KeyF6},
	tea.KeyF7:             {Code: uv.KeyF7},
	tea.KeyF8:             {Code: uv.KeyF8},
	tea.KeyF9:             {Code: uv.KeyF9},
	tea.KeyF10:            {Code: uv.KeyF10},
	tea.KeyF11:            {Code: uv.KeyF11},
	tea.KeyF12:            {Code: uv.KeyF12},
}
