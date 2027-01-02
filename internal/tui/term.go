package tui

import (
	"io"
	"sync"
	"sync/atomic"
	"time"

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
	runeTail  []byte
	edgeGlyph *uv.Cell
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

	inputPaused bool // rejected live input, waiting for an interrupt
	shared      []*sharedScreen
	shareMargin [2]shareMargins
	regions     [2]rowRange
	repeat      int
	regionWrap  int // last history row joins the first row below a fixed header
}

// seqGen numbers the changes of all screens, so a reconnected pane's new
// screen never repeats a number its old one gave.
var seqGen atomic.Uint64

// newScreen starts reading the emulator's input at once: it answers
// terminal queries while ssh output is written, before connect is called.
func newScreen(w, h int) *screen {
	w, h = max(1, w), max(1, h)
	s := &screen{vt: vt.NewEmulator(w, h), cols: w, rows: h,
		q: make(chan []byte, 1024), changed: make(chan struct{}, 1), mouse: map[ansi.Mode]bool{ansi.ModeAutoWrap: true}, osc52: true}
	s.wrapped, s.altWrap = make(map[int]int), make(map[int]int)
	s.scan.SetParamsSize(1)
	s.scan.SetDataSize(1)
	s.registerControls()
	go s.readInput()
	return s
}

const inputBlock = 32 << 10

func (s *screen) readInput() {
	defer close(s.q)
	buf := make([]byte, inputBlock)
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
			if op != shareStable {
				s.writeSharedControl(p[start:i+1], text, op, prev, ground)
				start = i + 1
			}
		}
	}
	s.writeRun(p[start:], text, shareStable, ground)
}

// writeSharedControl writes a run that ends with a control character or
// sequence a shared screen has to know of. The caller holds emulating and s.mu.
func (s *screen) writeSharedControl(p []byte, text bool, op shareOp, prev parser.State, ground bool) {
	if op == shareRepeat || indexControl(p[len(p)-1]) {
		last := len(p) - 1
		s.writeRun(p[:last], false, shareStable, prev == parser.GroundState)
		p = p[last:]
		if op != shareRepeat {
			s.indexWraps(p[0] == ansi.RI)
		}
	}
	if op == shareIndex {
		op = shareBoundary
		if s.vt.CursorPosition().Y >= s.vt.Height()-1 {
			op = shareMove
		}
	}
	s.writeRun(p, text, op, ground)
}

func (s *screen) writeCells(p []byte, text bool, op shareOp, ground bool) {
	if len(p) == 0 {
		return
	}
	if len(s.shared) > 0 || s.vt.ScrollbackLen() == histMax {
		s.keep()
	}
	top := s.added + s.vt.ScrollbackLen()
	pos, alt := s.vt.CursorPosition(), s.vt.IsAltScreen()
	margins := s.activeShareMargins()
	if text && s.textMayMoveRows(len(p), pos, alt, margins) {
		op = shareMove
	}
	prints := text || op == shareRepeat
	first := top + pos.Y
	if prints {
		first = s.writeRows(p, top, pos.Y, op)
	} else {
		_, _ = s.vt.Write(p)
	}
	if len(s.shared) > 0 {
		op = s.shareOpAfterWrite(pos, op)
		s.updateShared(sharePosition{top: top, y: pos.Y, alt: alt}, text, op, ground)
	}
	if prints {
		s.recordWraps(first, alt)
	}
}

// textMayMoveRows uses the grid before vt.Write with s.mu held.
func (s *screen) textMayMoveRows(n int, pos uv.Position, alt bool, margins *shareMargins) bool {
	remaining := s.vt.Width() - pos.X
	if alt && !margins.vertical {
		remaining += (s.vt.Height() - pos.Y - 1) * s.vt.Width()
	}
	return margins.horizontal || (alt || margins.vertical) && 2*n >= remaining
}

// shareOpAfterWrite checks the previous cursor against the new grid with s.mu held.
func (s *screen) shareOpAfterWrite(pos uv.Position, op shareOp) shareOp {
	// The main cursor can be outside the resized grid after leaving the
	// alternate screen. In that case its old position cannot locate writes.
	outside := pos.X < 0 || pos.X >= s.vt.Width() || pos.Y < 0 || pos.Y >= s.vt.Height()
	if op != shareRepeat && (outside || s.vt.ScrollbackLen() == histMax) {
		return shareMove
	}
	return op
}

// recordWraps starts at the absolute line before vt.Write with s.mu held.
func (s *screen) recordWraps(first int, alt bool) {
	wrapped := s.wrapped
	if alt {
		wrapped = s.altWrap
	}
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

type scrollPosition struct {
	on                  bool
	offset, total, page int
}

// scrollPos tells whether the scroll mode is on, how many lines the view is
// above the live screen, the lines in history and the page size.
func (s *screen) scrollPos() scrollPosition {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clampTop()
	live := s.liveTop()
	return scrollPosition{
		on:     s.scroll,
		offset: live - s.top,
		total:  len(s.hist) + live - s.added,
		page:   max(1, s.viewRows()-1),
	}
}

func (s *screen) alt() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.vt.IsAltScreen()
}

func (s *screen) lastOutput() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.outAt
}
