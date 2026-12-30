package tui

import (
	"slices"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"

	"github.com/malkafen/sx/internal/share"
)

// sharedScreen keeps the private rows of one share under the terminal lock.
// Main screen and history use absolute line numbers. Alternate rows use -1-y.
type sharedScreen struct {
	*screen
	private  map[int]bool
	paused   bool
	pending  bool
	didPause bool
	released bool
}

func (s *screen) share(paused bool) *sharedScreen {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := &sharedScreen{screen: s, private: make(map[int]bool), paused: paused, didPause: paused}
	s.shared = append(s.shared, src)
	if paused {
		for line := s.added - len(s.hist); line < s.added+s.vt.Height(); line++ {
			src.private[line] = true
		}
		src.maskScreen()
	}
	return src
}

func (s *sharedScreen) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Keep the old source safe for an HTTP request already holding it.
	s.released = true
	s.shared = slices.DeleteFunc(s.shared, func(src *sharedScreen) bool { return src == s })
}

func (s *sharedScreen) pause(on bool) {
	s.paused = on
	s.didPause = s.didPause || on
	if !on && s.scan.State() != parser.GroundState {
		s.pending = true
	}
}

func (s *sharedScreen) Text(from int) share.Text {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.released {
		return share.Text{CurX: -1, CurY: -1, Lines: []string{}}
	}
	return s.text(from, s.private)
}

func (s *screen) shareRow(y int) int {
	if s.vt.IsAltScreen() {
		return -1 - y
	}
	return s.added + s.vt.ScrollbackLen() + y
}

func (s *sharedScreen) switchScreen(alt bool) {
	if alt {
		for line := range s.private {
			if line < 0 {
				delete(s.private, line)
			}
		}
		return
	}
	for y := range s.vt.Height() {
		line := s.shareRow(y)
		if s.private[line] && s.blankRow(y) {
			delete(s.private, line)
		}
	}
}

func (s *sharedScreen) maskScreen() {
	for y := range s.vt.Height() {
		line := s.shareRow(y)
		if s.blankRow(y) {
			delete(s.private, line)
		} else {
			s.private[line] = true
		}
	}
}

func (s *sharedScreen) hasPrivateRows(alt bool, top int) bool {
	for line := range s.private {
		if (alt && line < 0) || (!alt && line >= top) {
			return true
		}
	}
	return false
}

type sharePosition struct {
	top, y int
	alt    bool
}

// updateShared is called after an operation with the previous scrollback end
// and cursor. Unknown row movements can retain private text at any position.
func (s *screen) updateShared(before sharePosition, text bool, op shareOp, ground bool) {
	end := s.added + s.vt.ScrollbackLen()
	ambiguous := op == shareMove || op == shareRepeat
	for _, src := range s.shared {
		private := src.paused || src.pending || op == shareRepeat && src.didPause
		if src.pending && ground {
			src.pending = false
		}
		if ambiguous {
			src.maskMovedRows(before, end, private)
		} else if private {
			src.maskWrite(before, end, text)
		}
	}
}

func (s *sharedScreen) maskMovedRows(before sharePosition, end int, private bool) {
	movingPrivate := private || s.hasPrivateRows(before.alt, before.top)
	if movingPrivate {
		s.maskHistory(before.top, end)
	}
	if movingPrivate || s.hasPrivateRows(s.vt.IsAltScreen(), end) {
		s.maskScreen()
	}
}

func (s *sharedScreen) maskHistory(top, end int) {
	for line := top; line < end; line++ {
		s.private[line] = true
	}
}

func (s *sharedScreen) maskWrite(before sharePosition, end int, text bool) {
	s.maskHistory(before.top, end)
	if !text {
		return
	}
	for row := before.top + before.y; row <= end+s.vt.CursorPosition().Y; row++ {
		if before.alt {
			s.private[-1-(row-before.top)] = true
		} else {
			s.private[row] = true
		}
	}
}

type shareMargins struct {
	vertical, horizontal bool
}

func (s *screen) activeShareMargins() *shareMargins {
	if s.vt.IsAltScreen() {
		return &s.shareMargin[1]
	}
	return &s.shareMargin[0]
}

type shareOp uint8

const (
	shareStable shareOp = iota
	shareBoundary
	shareIndex
	shareMove
	shareRepeat
)

// Ordinary main-screen scrolls preserve absolute row numbers. A restricted
// scroll region or alternate screen can move rows without preserving them.
func (s *screen) shareControl(state parser.State, action parser.Action, c byte) shareOp {
	if action == parser.ExecuteAction {
		return s.shareExecute(c)
	}
	switch state {
	case parser.CsiEntryState, parser.CsiParamState, parser.CsiIntermediateState:
		return s.shareCSI()
	case parser.EscapeState:
		switch c {
		case 'M', 'c':
			return shareMove
		case 'D':
			margins := s.activeShareMargins()
			if margins.vertical || margins.horizontal || s.vt.IsAltScreen() {
				return shareMove
			}
		}
	}
	return shareStable
}

func (s *screen) shareExecute(c byte) shareOp {
	if c == ansi.RI {
		return shareMove
	}
	if !indexControl(c) {
		return shareStable
	}
	margins := s.activeShareMargins()
	if margins.vertical || margins.horizontal {
		return shareMove
	}
	if s.vt.IsAltScreen() {
		return shareIndex
	}
	return shareStable
}

func (s *screen) shareCSI() shareOp {
	switch s.scan.Command() {
	case 'r', 's', ansi.Command('?', 0, 'h'), ansi.Command('?', 0, 'l'):
		return shareBoundary
	case 'J':
		if mode, _ := s.scan.Param(0, 0); mode == 2 || mode == 3 {
			return shareMove
		}
	case 'L', 'M', 'S', 'T':
		return shareMove
	case 'b':
		return shareRepeat
	}
	return shareStable
}
