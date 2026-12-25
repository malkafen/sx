package tui

import (
	tea "github.com/charmbracelet/bubbletea"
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

func (s *screen) sendMouse(e tea.MouseMsg, x, y int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.wantsMouse(e) {
		return
	}
	m := s.mouseEvent(e, x, y)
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

// wantsMouse tells whether the mouse modes of the program let the event
// through; that one of them is on is checked by mouseOn. s.mu is held.
func (s *screen) wantsMouse(e tea.MouseMsg) bool {
	if e.Action == tea.MouseActionMotion && !s.mouse[ansi.ModeMouseAnyEvent] &&
		(!s.mouse[ansi.ModeMouseButtonEvent] || e.Button == tea.MouseButtonNone) {
		return false
	}
	if e.Action == tea.MouseActionRelease && s.mouse[ansi.ModeMouseX10] &&
		!s.mouse[ansi.ModeMouseNormal] && !s.mouse[ansi.ModeMouseButtonEvent] && !s.mouse[ansi.ModeMouseAnyEvent] {
		return false
	}
	return true
}

// mouseEvent uses the current mouse encoding with s.mu held.
func (s *screen) mouseEvent(e tea.MouseMsg, x, y int) uv.Mouse {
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
