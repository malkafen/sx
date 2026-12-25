package tui

import (
	"strings"
	"testing"
	"testing/synctest"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestScreenQueryBacklog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(12, 4)
		defer s.close()
		writeScreen(t, s, "\x1b[2;5H\x1b[6n\x1b[c")
		var in strings.Builder
		s.connect(&in)
		writeScreen(t, s, "ab\x1b[6n")
		synctest.Wait()
		if got, want := in.String(), "\x1b[2;5R\x1b[?62;1;6;22c\x1b[2;7R"; got != want {
			t.Fatalf("answers = %q, want %q", got, want)
		}
	})
}

func TestScreenFullInputQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(8, 2)
		defer s.close()
		for range cap(s.q) {
			s.q <- []byte("x")
		}
		writeScreen(t, s, "\x1b[5n\x1b[6nok")
		synctest.Wait()
		checkRows(t, s.lines(false), "ok", "")
		var in strings.Builder
		s.connect(&in)
		synctest.Wait()
		s.send("!")
		synctest.Wait()
		if got := in.String(); got != strings.Repeat("x", cap(s.q))+"!" {
			t.Fatalf("drained input = %q", got)
		}
	})
}

type mouseReports struct {
	name, code           string
	flag                 ansi.Mode
	release, drag, hover bool
}

func TestScreenMouseBytes(t *testing.T) {
	for _, mode := range []mouseReports{
		{"X10", "9", ansi.ModeMouseX10, false, false, false},
		{"normal", "1000", ansi.ModeMouseNormal, true, false, false},
		{"button", "1002", ansi.ModeMouseButtonEvent, true, true, false},
		{"any", "1003", ansi.ModeMouseAnyEvent, true, true, true},
	} {
		for _, sgr := range []bool{false, true} {
			name := mode.name + "/legacy"
			if sgr {
				name = mode.name + "/SGR"
			}
			t.Run(name, func(t *testing.T) {
				checkMouseMode(t, mode, sgr)
			})
		}
	}
}

func checkMouseMode(t *testing.T, mode mouseReports, sgr bool) {
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(12, 5)
		defer s.close()
		enable := "\x1b[?" + mode.code + "h"
		if sgr {
			enable += "\x1b[?1006h"
		}
		writeScreen(t, s, enable)
		if !s.mouse[mode.flag] || s.mouse[ansi.ModeMouseExtSgr] != sgr {
			t.Fatalf("enabled modes = %v", s.mouse)
		}
		checkMouseEvents(t, s, sgr, mode)
		writeScreen(t, s, "\x1b[?"+mode.code+"l\x1b[?1006l")
		for _, flag := range []ansi.Mode{mode.flag, ansi.ModeMouseExtSgr} {
			if _, ok := s.mouse[flag]; ok {
				t.Errorf("mode %v still present", flag)
			}
		}
	})
}

func checkMouseEvents(t *testing.T, s *screen, sgr bool, mode mouseReports) {
	t.Helper()
	var in strings.Builder
	s.connect(&in)
	for _, tc := range []struct {
		event       tea.MouseMsg
		legacy, sgr string
		send        bool
	}{
		{tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}, "\x1b[M %#", "\x1b[<0;5;3M", true},
		{tea.MouseMsg{Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft}, "\x1b[M#%#", "\x1b[<0;5;3m", mode.release},
		{tea.MouseMsg{Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft}, "\x1b[M@%#", "\x1b[<32;5;3M", mode.drag},
		{tea.MouseMsg{Action: tea.MouseActionMotion}, "\x1b[MC%#", "\x1b[<35;5;3M", mode.hover},
		{tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown}, "\x1b[Ma%#", "\x1b[<65;5;3M", true},
		{tea.MouseMsg{Button: tea.MouseButtonLeft, Shift: true}, "\x1b[M$%#", "\x1b[<4;5;3M", true},
		{tea.MouseMsg{Button: tea.MouseButtonLeft, Alt: true}, "\x1b[M(%#", "\x1b[<8;5;3M", true},
		{tea.MouseMsg{Button: tea.MouseButtonLeft, Ctrl: true}, "\x1b[M0%#", "\x1b[<16;5;3M", true},
		{tea.MouseMsg{Button: tea.MouseButtonRight, Shift: true, Alt: true, Ctrl: true}, "\x1b[M>%#", "\x1b[<30;5;3M", true},
	} {
		s.sendMouse(tc.event, 4, 2)
		synctest.Wait()
		want := tc.legacy
		if sgr {
			want = tc.sgr
		}
		if !tc.send {
			want = ""
		}
		if got := in.String(); got != want {
			t.Errorf("%v: sent %q, want %q", tc.event, got, want)
		}
		in.Reset()
	}
}

func TestScreenAltKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(6, 2)
		defer s.close()
		var in strings.Builder
		s.connect(&in)
		s.selLine(0)
		s.key(tea.KeyMsg{Type: tea.KeyCtrlC, Alt: true})
		s.key(tea.KeyMsg{Type: tea.KeyUp, Alt: true})
		synctest.Wait()
		if got, want := in.String(), "\x1b\x03\x1b[1;3A"; got != want || s.hasSel() {
			t.Fatalf("keys = %q, want %q, selected %t", got, want, s.hasSel())
		}
	})
}
