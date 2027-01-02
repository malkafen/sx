package tui

import (
	"testing"

	"github.com/malkafen/sx/internal/share"
)

func TestSplitClusterInPane(t *testing.T) {
	for _, text := range []string{"before e\u0301 after", "before 界\u0301 after", "before 👩\u200d🚀 after", "e\u0301\u0327界\u0301🇯🇵"} {
		for _, chunk := range []string{"whole", "rune", "byte", "random"} {
			t.Run(text+"/"+chunk, func(t *testing.T) {
				s := newScreen(80, 3)
				defer s.close()
				if chunk == "rune" {
					for _, r := range text {
						writeScreen(t, s, string(r))
					}
				} else {
					writeChunks(t, s, text, chunk)
				}
				row := s.lines(false)[0]
				s.selStart(0, 0)
				s.selTo(0, 79)
				if got := s.selText(); row != text || got != text {
					t.Errorf("row %q, selection %q, want %q", row, got, text)
				}
			})
		}
	}
}

func TestSplitClusterCursor(t *testing.T) {
	for _, tc := range []struct {
		prefix, text, first, second string
		x, y                        int
	}{
		{"", "abe\u0301x", "abe\u0301x", "", 3, 0},
		{"", "abce\u0301x", "abce\u0301", "x", 1, 1},
		{"\x1b[?1049h", "abce\u0301x", "abce\u0301", "x", 1, 1},
		{"\x1b[?7l", "e\u0301界\u0301", "e\u0301界\u0301", "", 3, 0},
		{"abce\x1b[3G", "e\u0301", "abe\u0301e", "", 3, 0},
	} {
		s := newScreen(4, 2)
		defer s.close()
		writeScreen(t, s, tc.prefix)
		writeChunks(t, s, tc.text, "byte")
		checkRows(t, s.lines(false), tc.first, tc.second)
		if p := s.vt.CursorPosition(); p.X != tc.x || p.Y != tc.y {
			t.Errorf("%q: cursor %v", tc.text, p)
		}
	}
}

func TestSplitClusterAfterControl(t *testing.T) {
	for _, control := range []string{"\x1b[0m", "\x1b[D\x1b[C", "\x1b[1;2H", "\r\x1b[C"} {
		s := newScreen(6, 2)
		defer s.close()
		writeScreen(t, s, "e")
		writeChunks(t, s, control+"\u0301x", "byte")
		checkRows(t, s.lines(false), "ex", "")
	}
}

func TestSplitClusterDuringPause(t *testing.T) {
	s := newScreen(10, 2)
	defer s.close()
	src := s.share(false)
	defer src.release()
	writeScreen(t, s, "e")
	s.mu.Lock()
	src.pause(true)
	s.mu.Unlock()
	writeScreen(t, s, "\xcc")
	s.mu.Lock()
	src.pause(false)
	s.mu.Unlock()
	writeScreen(t, s, "\x81")
	checkRows(t, s.lines(false), "e\u0301", "")
	checkRows(t, src.Text(0).Lines, share.HiddenLine)
}

func TestSplitClusterSingleRowScroll(t *testing.T) {
	for _, prefix := range []string{"", "\x1b[?1049h"} {
		for _, glyph := range []string{"ж\u0308\u0301", " \u0301"} {
			s := newScreen(2, 1)
			defer s.close()
			writeChunks(t, s, prefix+"ee"+glyph+"x", "byte")
			checkRows(t, s.lines(false), glyph+"x")
		}
	}
}

func TestSplitClusterSingleColumn(t *testing.T) {
	for _, prefix := range []string{"", "\x1b[?1049h"} {
		s := newScreen(1, 1)
		defer s.close()
		writeChunks(t, s, prefix+"xe\u0301", "byte")
		checkRows(t, s.lines(false), "e\u0301")
	}
}

func TestSplitClusterOverWideCell(t *testing.T) {
	for _, glyph := range []string{"e\u0301", " \u0301"} {
		s := newScreen(2, 1)
		defer s.close()
		writeChunks(t, s, "\x1b[?1049h界\x1b[2G"+glyph, "byte")
		checkRows(t, s.lines(false), " "+glyph)
	}
}
