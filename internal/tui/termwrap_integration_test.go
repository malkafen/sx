package tui

import (
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

func TestHistoryJoinAfterLineEdit(t *testing.T) {
	s := newScreen(5, 4)
	defer s.close()
	writeScreen(t, s, "HEAD\x1b[2;3r\x1b[2;1H01234TAIL\n\x1b[2;5H\x1b[K\x1b[3;1H\n")
	s.setScroll(true)
	s.scrollBy(2)
	s.selStart(0, 0)
	s.selTo(1, 4)
	if got := s.selText(); got != "01234TAIL" {
		t.Errorf("selected %q", got)
	}
}

func TestLongRepeatAfterWrap(t *testing.T) {
	for _, prefix := range []string{"", "\x1b[?1049h"} {
		s := newScreen(5, 4)
		defer s.close()
		writeScreen(t, s, prefix+"0123456789abcdeTAIL\x1b[HABCDE\x1b[10b\r\nnew")
		s.selStart(2, 0)
		s.selTo(3, 4)
		if got := s.selText(); got != "EEEEE\nnewL" {
			t.Errorf("%q: selected %q", prefix, got)
		}
	}
}

func TestLongRepeatBeforeEdge(t *testing.T) {
	for _, prefix := range []string{"", "\x1b[?1049h"} {
		s := newScreen(5, 4)
		defer s.close()
		writeScreen(t, s, prefix+"0123456789TAIL\x1b[HA\x1b[H\x1b[9b")
		s.selStart(1, 0)
		s.selTo(2, 4)
		if got := s.selText(); got != "AAAA9TAIL" {
			t.Errorf("%q: selected %q", prefix, got)
		}
	}
}

func TestEditWideWrap(t *testing.T) {
	for _, tc := range []struct{ edit, want string }{
		{"\x1b[1;4HX", "abcX\nTAIL"},
		{"\x1b[1;4H\u200b|X", "abcX\nTAIL"},
		{"\x1b[1;4H\x1b[X", "abc\nTAIL"},
		{"\x1b[1;4H\x1b[1K", "\nTAIL"},
		{"\x1b[HABC", "ABC界TAIL"},
		{"\x1b[H\x1b[3X", "   界TAIL"},
	} {
		for _, prefix := range []string{"", "\x1b[?1049h"} {
			s := newScreen(5, 2)
			defer s.close()
			writeScreen(t, s, prefix+"abc45TAIL")
			s.vt.SetCell(3, 0, &uv.Cell{Content: "界", Width: 2})
			for _, part := range strings.Split(tc.edit, "|") {
				writeScreen(t, s, part)
			}
			s.selStart(0, 0)
			s.selTo(1, 4)
			if got := s.selText(); got != tc.want {
				t.Errorf("%q %q: got %q, want %q", prefix, tc.edit, got, tc.want)
			}
		}
	}
}

func TestWrapSplitRune(t *testing.T) {
	s := newScreen(4, 3)
	defer s.close()
	writeScreen(t, s, "abc")
	writeScreen(t, s, "xy\xe7")
	writeScreen(t, s, "\x95\x8c")
	checkRows(t, s.lines(false), "abcx", "y界", "")
}

func TestOverwriteWithoutAutoWrap(t *testing.T) {
	s := newScreen(4, 2)
	defer s.close()
	writeScreen(t, s, "abcdTAIL\x1b[?7l\x1b[1;4Hwxyz")
	s.selStart(0, 0)
	s.selTo(1, 3)
	if got := s.selText(); got != "abcz\nTAIL" {
		t.Errorf("selected %q", got)
	}
}

func TestRewriteAcrossWideWrap(t *testing.T) {
	for _, tc := range []struct{ edit, want string }{
		{"ABCDEfghX", "fghX\nTAIL"},
		{"A\x1b[8b", "AAAA\nTAIL"},
		{"ABCDEfgh", "fgh界TAIL"},
		{"A\x1b[7b", "AAA界TAIL"},
	} {
		for _, prefix := range []string{"", "\x1b[?1049h"} {
			for _, chunk := range []string{"whole", "byte", "random"} {
				s := newScreen(5, 3)
				defer s.close()
				writeScreen(t, s, prefix+"01234abc45TAIL")
				s.vt.SetCell(3, 1, &uv.Cell{Content: "界", Width: 2})
				writeChunks(t, s, "\x1b[H"+tc.edit, chunk)
				s.selStart(1, 0)
				s.selTo(2, 4)
				if got := s.selText(); got != tc.want {
					t.Errorf("%q %q %s: got %q, want %q", prefix, tc.edit, chunk, got, tc.want)
				}
			}
		}
	}
}

func TestSingleColumnWrapAfterRewrite(t *testing.T) {
	for _, prefix := range []string{"", "\x1b[?1049h"} {
		for _, chunk := range []string{"whole", "byte"} {
			s := newScreen(1, 4)
			defer s.close()
			writeScreen(t, s, prefix+"abcd\x1b[H")
			writeChunks(t, s, "XY", chunk)
			s.selStart(0, 0)
			s.selTo(3, 0)
			if got := s.selText(); got != "XY\ncd" {
				t.Errorf("%q %s: selected %q", prefix, chunk, got)
			}
		}
	}
}
