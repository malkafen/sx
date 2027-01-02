package tui

import "testing"

func TestEditedWrap(t *testing.T) {
	for _, tc := range []struct {
		before, edit, want string
		row                int
	}{
		{"01234TAIL", "XX", "XX234TAIL", 0},
		{"01234TAIL", "\x1b[5G\x1b[0b", "01234TAIL", 0},
		{"01234TAIL", "\x1b[0@", "01234TAIL", 0},
		{"01234TAIL", "\x1b[0P", "01234TAIL", 0},
		{"01234TAIL", "\x1b[2;3r\x1b[H\x1b[P", "01234TAIL", 0},
		{"01234TAIL", "\x1b[Jone\r\ntwo", "one\ntwo", 0},
		{"01234TAIL", "\x1b[2;5H\x1b[1J\x1b[Hone\r\ntwo", "one\ntwo", 0},
		{"01234TAIL", "\x1bcone\r\ntwo", "one\ntwo", 0},
		{"01234TAIL", "AB界", "AB界4TAIL", 0},
		{"01234TAIL", "ABCDE", "ABCDE\nTAIL", 0},
		{"01234TAIL", "\x1b[?7l\x1b[5GXY", "0123Y\nTAIL", 0},
		{"01234TAIL", "01234", "01234\nTAIL", 0},
		{"01234TAIL", "\x1b[2G\x1b[1K", "  234TAIL", 0},
		{"01234TAIL", "\x1b[@", " 0123\nTAIL", 0},
		{"01234TAIL", "\x1b[P", "1234\nTAIL", 0},
		{"abc界TAIL", "\x1b[3X", "   界TAIL", 0},
		{"abc界TAIL", "\x1b[4G\x1b[X", "abc\nTAIL", 0},
		{"abc界TAIL", "XX", "XXc界TAIL", 0},
		{"abc界TAIL", "ABCD", "ABCD\nTAIL", 0},
		{"0123界end", "ABC", "ABC3界end", 0},
		{"0123界end", "ABCD", "ABCD\n界end", 0},
		{"0123456789TAIL", "ABCDE\x1b[4b", "EEEE9TAIL", 1},
		{"0123456789TAIL", "ABCDE\x1b[5b", "EEEEE\nTAIL", 1},
		{"01234abc界TAIL", "A\x1b[7b", "AAA界TAIL", 1},
		{"01234abc界TAIL", "A\x1b[8b", "AAAA\nTAIL", 1},
	} {
		t.Run(tc.before+"/"+tc.edit, func(t *testing.T) {
			for _, prefix := range []string{"", "\x1b[?1049h"} {
				for _, chunk := range []string{"whole", "byte", "random"} {
					s := newScreen(5, 3)
					defer s.close()
					writeChunks(t, s, prefix+tc.before+"\x1b[H"+tc.edit, chunk)
					s.selStart(tc.row, 0)
					s.selTo(tc.row+1, 4)
					if got := s.selText(); got != tc.want {
						t.Errorf("%q %s: got %q, want %q", prefix, chunk, got, tc.want)
					}
				}
			}
		})
	}
}

func TestEditedWrapSingleColumn(t *testing.T) {
	s := newScreen(1, 4)
	defer s.close()
	writeChunks(t, s, "abcd\x1b[HXY", "byte")
	s.selStart(0, 0)
	s.selTo(3, 0)
	if got := s.selText(); got != "XY\ncd" {
		t.Fatalf("selected %q", got)
	}
}

func TestEditedWrapAfterResize(t *testing.T) {
	for _, tc := range []struct{ edit, want string }{
		{"XX", "XX234TAIL"},
		{"ABCDE", "ABCDE\nTAIL"},
		{"\x1b[5X", "\nTAIL"},
	} {
		s := newScreen(5, 2)
		defer s.close()
		writeScreen(t, s, "01234TAIL")
		s.resize(10, 2)
		writeScreen(t, s, "\x1b[H"+tc.edit+"\x1b[2;1H\n")
		s.setScroll(true)
		s.scrollBy(1)
		s.selStart(0, 0)
		s.selTo(1, 9)
		if got := s.selText(); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.edit, got, tc.want)
		}
	}
}
