package tui

import (
	"unicode"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

func (s *screen) mouseOn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mouse[ansi.ModeMouseX10] || s.mouse[ansi.ModeMouseNormal] ||
		s.mouse[ansi.ModeMouseButtonEvent] || s.mouse[ansi.ModeMouseAnyEvent]
}

func (s *screen) sendMouse(e pointerEvent, x, y int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.wantsMouse(e) {
		return
	}
	m := s.mouseEvent(e, x, y)
	switch {
	case e.wheel():
		s.vt.SendMouse(vt.MouseWheel(m))
	case e.Action == mousePress:
		s.vt.SendMouse(vt.MouseClick(m))
	case e.Action == mouseRelease:
		s.vt.SendMouse(vt.MouseRelease(m))
	case e.Action == mouseMotion:
		s.vt.SendMouse(vt.MouseMotion(m))
	}
}

// wantsMouse tells whether the mouse modes of the program let the event
// through; that one of them is on is checked by mouseOn. s.mu is held.
func (s *screen) wantsMouse(e pointerEvent) bool {
	if e.Action == mouseMotion && !s.mouse[ansi.ModeMouseAnyEvent] &&
		(!s.mouse[ansi.ModeMouseButtonEvent] || e.Button == tea.MouseNone) {
		return false
	}
	if e.Action == mouseRelease && s.mouse[ansi.ModeMouseX10] &&
		!s.mouse[ansi.ModeMouseNormal] && !s.mouse[ansi.ModeMouseButtonEvent] && !s.mouse[ansi.ModeMouseAnyEvent] {
		return false
	}
	return true
}

// mouseEvent uses the current mouse encoding with s.mu held.
func (s *screen) mouseEvent(e pointerEvent, x, y int) uv.Mouse {
	m := uv.Mouse{X: x, Y: y, Button: uv.MouseButton(e.Button)}
	if e.Action == mouseRelease && !s.mouse[ansi.ModeMouseExtSgr] {
		m.Button = uv.MouseNone
	}
	m.Mod = e.Mod
	return m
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

func (s *screen) key(msg tea.Msg) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inputPaused && !liveInterrupt(msg) {
		return false
	}
	// The last block of the previous pipe write may still be entering q.
	if replayBlocks(msg) > cap(s.q)-len(s.q)-1 {
		s.inputPaused = true
		return false
	}
	s.inputPaused = false
	s.anchored, s.sel = false, false
	switch k := msg.(type) {
	case tea.PasteMsg:
		s.vt.Paste(k.Content)
	case tea.KeyPressMsg:
		s.press(k)
	}
	return true
}

func (s *screen) replay(typed []tea.Msg) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The pipe reader may still be queuing the last block of a prior
	// write. Holding mu excludes other writers until the entire replay ends.
	free := cap(s.q) - len(s.q) - 1
	for _, msg := range typed {
		blocks := replayBlocks(msg)
		if blocks == 0 || blocks > free {
			return false
		}
		free -= blocks
	}
	s.anchored, s.sel = false, false
	for _, msg := range typed {
		switch k := msg.(type) {
		case tea.PasteMsg:
			s.vt.Paste(k.Content)
		case tea.KeyPressMsg:
			s.press(k)
		}
	}
	return true
}

// Each x/vt pipe write starts a fresh block, even for a single key.
func replayBlocks(msg tea.Msg) int {
	var size int
	switch k := msg.(type) {
	case tea.PasteMsg:
		size = len(k.Content) + len(ansi.BracketedPasteStart) + len(ansi.BracketedPasteEnd)
	case tea.KeyPressMsg:
		if k.Text == "" {
			return 1
		}
		size = len(k.Text)
		if k.Mod&tea.ModAlt != 0 {
			size++
		}
	default:
		return 0
	}
	return (size + inputBlock - 1) / inputBlock
}

func (s *screen) press(k tea.KeyPressMsg) {
	// x/vt falls back to a replacement character for unsupported special keys.
	switch {
	case k.Text == "" && !paneKey(k.Code):
		return
	case k.Code == tea.KeyKpDivide:
		k.Code = '/'
	}
	if k.Text != "" {
		text := k.Text
		if k.Mod&tea.ModAlt != 0 {
			text = "\x1b" + text
		}
		s.vt.SendText(text)
		return
	}
	// Lock state and repeat metadata do not change the bytes of a legacy key.
	s.vt.SendKey(terminalKey(k))
}

func (s *screen) wheelKey(key tea.KeyPressMsg) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.anchored, s.sel = false, false
	s.press(key)
}

// Alt can clear Text even for printable keys. The decoder keeps the
// shifted character separately and may report the physical Ctrl key too.
func terminalKey(k tea.KeyPressMsg) uv.KeyPressEvent {
	code := k.Code
	mod := k.Mod & (tea.ModCtrl | tea.ModAlt | tea.ModShift)
	if mod&tea.ModCtrl != 0 {
		if code > unicode.MaxASCII && k.BaseCode > 0 {
			code = k.BaseCode
		}
		if code == '@' {
			code = tea.KeySpace
		}
	} else if mod&tea.ModShift != 0 && unicode.IsPrint(code) {
		code = unicode.ToUpper(code)
		if k.ShiftedCode != 0 {
			code = k.ShiftedCode
		}
		mod &^= tea.ModShift
	}
	return uv.KeyPressEvent{Code: code, Mod: mod}
}

func paneKey(code rune) bool {
	switch {
	case code <= unicode.MaxRune, code >= tea.KeyUp && code <= tea.KeyLeft:
		return true
	case code == tea.KeyInsert || code == tea.KeyDelete, code >= tea.KeyPgUp && code <= tea.KeyEnd:
		return true
	case code >= tea.KeyKpEnter && code <= tea.KeyKp9, code >= tea.KeyF1 && code <= tea.KeyF12:
		return true
	}
	return false
}
