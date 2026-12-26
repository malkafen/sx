package tui

import (
	"encoding/base64"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

// registerControls sets the handlers of control sequences. The emulator calls
// them inside s.vt.Write with s.mu held: they must not lock it.
func (s *screen) registerControls() {
	s.mouse[ansi.ModeAutoWrap] = true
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
	s.registerRowMoves()

	s.vt.RegisterOscHandler(52, s.handleClipboard)

	s.vt.RegisterCsiHandler(ansi.Command(0, 0, 'J'), s.handleEraseDisplay)
	s.vt.RegisterCsiHandler('K', s.handleEraseLine)
	s.vt.RegisterCsiHandler('n', s.handleStatusReport)
	s.vt.RegisterCsiHandler('X', s.handleEraseCharacters)
	s.vt.RegisterCsiHandler('@', s.handleShiftCharacters)
	s.vt.RegisterCsiHandler('P', s.handleShiftCharacters)

	s.vt.RegisterCsiHandler('r', s.handleVerticalMargins)
	s.vt.RegisterCsiHandler('s', s.handleHorizontalMargins)
	s.vt.RegisterEscHandler('c', s.handleReset)

	s.vt.RegisterCsiHandler(ansi.Command(0, ' ', 'q'), s.handleCursorShape)
	s.vt.RegisterCsiHandler('b', s.handleRepeatAtEdge)
}

// x/vt answers the ANSI operating status query with a private DEC report.
func (s *screen) handleStatusReport(params ansi.Params) bool {
	if n, _, _ := params.Param(0, 0); n != 5 {
		return false
	}
	s.vt.SendText(ansi.DeviceStatusReport(ansi.ANSIStatusReport(0)))
	return true
}

func (s *screen) handleRepeatAtEdge(params ansi.Params) bool {
	n, _, _ := params.Param(0, 1)
	if n <= 1 || s.edgeRepeat != 0 || s.vt.CursorPosition().X != s.vt.Width()-1 {
		return false
	}
	if total, _ := s.scan.Param(0, 1); total > s.vt.Width() && (s.vt.IsAltScreen() || s.activeShareMargins().horizontal) {
		// Only the first replayed chunk can inherit a pending wrap.
		if n == total || n+s.repeat != total {
			return false
		}
	}
	s.edgeRepeat = n
	return true
}

func (s *screen) handleClipboard(data []byte) bool {
	if !s.osc52 {
		return true
	}
	parts := strings.SplitN(string(data), ";", 3)
	if len(parts) != 3 || parts[0] != "52" || parts[2] == "" || len(parts[2]) > base64.StdEncoding.EncodedLen(1<<20) {
		return true
	}
	if !validClipboardSelection(parts[1]) {
		return true
	}
	payload := parts[2] + strings.Repeat("=", (4-len(parts[2])%4)%4)
	b, err := base64.StdEncoding.Strict().DecodeString(payload)
	if err == nil && len(b) > 0 && len(b) <= 1<<20 {
		s.clipboard, s.clipAt = string(b), clipSeq.Add(1)
	}
	return true
}

func validClipboardSelection(selection string) bool {
	for _, c := range selection {
		if !strings.ContainsRune("cpsq01234567", c) {
			return false
		}
	}
	return true
}

func (s *screen) handleEraseDisplay(params ansi.Params) bool {
	n, _, _ := params.Param(0, 0)
	if !s.vt.IsAltScreen() && s.erasesRegionStart(n) {
		s.regionWrap = 0
	}
	switch n {
	case 0:
		s.eraseWraps(s.vt.CursorPosition().Y, s.vt.Height())
	case 1:
		// x/vt clears the whole cursor row as well as the rows above it.
		s.eraseWraps(0, s.vt.CursorPosition().Y+1)
	case 2, 3:
		s.clearWraps(n)
	}
	return false
}

func (s *screen) erasesRegionStart(mode int) bool {
	pos, top := s.vt.CursorPosition(), s.scrollRows().top
	switch mode {
	case 0:
		return pos.Y < top || pos.Y == top && pos.X == 0
	case 1:
		return pos.Y >= top
	}
	return mode == 2 || mode == 3
}

func (s *screen) handleEraseLine(params ansi.Params) bool {
	pos := s.vt.CursorPosition()
	n, _, _ := params.Param(0, 0)
	if n == 0 || n == 2 || n == 1 && pos.X+1 >= s.wrapEdge(pos.Y) {
		s.eraseWraps(pos.Y, pos.Y+1)
	}
	return false
}

func (s *screen) handleEraseCharacters(params ansi.Params) bool {
	pos := s.vt.CursorPosition()
	n, _, _ := params.Param(0, 1)
	if pos.X+max(1, n) >= s.wrapEdge(pos.Y) {
		s.eraseWraps(pos.Y, pos.Y+1)
	}
	return false
}

func (s *screen) handleShiftCharacters(ansi.Params) bool {
	y := s.vt.CursorPosition().Y
	s.eraseWraps(y, y+1)
	return false
}

func (s *screen) handleVerticalMargins(params ansi.Params) bool {
	top, _, _ := params.Param(0, 1)
	bottom, _, _ := params.Param(1, s.vt.Height())
	top = max(1, top)
	if bottom < 1 || bottom > s.vt.Height() {
		bottom = s.vt.Height()
	}
	if top < bottom {
		if !s.vt.IsAltScreen() && top-1 != s.scrollRows().top {
			s.regionWrap = 0
		}
		s.activeShareMargins().vertical = top != 1 || bottom != s.vt.Height()
		r := s.wrapRegion()
		r.top, r.end = top-1, bottom
	}
	return false
}

func (s *screen) handleHorizontalMargins(params ansi.Params) bool {
	if s.mouse[ansi.ModeLeftRightMargin] {
		left, _, _ := params.Param(0, 1)
		right, _, _ := params.Param(1, s.vt.Width())
		left = max(1, left)
		if right < 1 || right > s.vt.Width() {
			right = s.vt.Width()
		}
		if left < right {
			r := s.wrapRegion()
			r.left, r.right = left-1, right
			s.activeShareMargins().horizontal = left != 1 || right != s.vt.Width()
		}
	}
	return false
}

func (s *screen) handleReset() bool {
	clear(s.altWrap)
	top := s.added + s.vt.ScrollbackLen()
	for line := range s.wrapped {
		if line >= top {
			delete(s.wrapped, line)
		}
	}
	s.shareMargin = [2]shareMargins{}
	s.regions = [2]rowRange{}
	s.regionWrap = 0
	return false
}

func (s *screen) handleCursorShape(params ansi.Params) bool {
	s.shape = 0
	if n, _, ok := params.Param(0, 0); ok && n <= 6 {
		s.shape = n
	}
	return false // the emulator keeps its own state too
}
