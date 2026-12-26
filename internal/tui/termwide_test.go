package tui

import (
	"testing"

	"github.com/malkafen/sx/internal/share"
)

func TestWideWrapAtEdge(t *testing.T) {
	for _, tc := range []struct{ text, a, b string }{
		{"ab界x", "ab界", "x"},
		{"abc界x", "abc", "界x"},
		{"ab😊x", "ab😊", "x"},
		{"abcd界", "abcd", "界"},
		{"界界界", "界界", "界"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			for _, chunk := range []string{"whole", "byte", "random"} {
				s := newScreen(4, 2)
				defer s.close()
				writeChunks(t, s, tc.text, chunk)
				checkRows(t, s.lines(false), tc.a, tc.b)
				s.selStart(0, 0)
				s.selTo(1, 3)
				if got := s.selText(); got != tc.text {
					t.Errorf("selected %q, want %q", got, tc.text)
				}
			}
		})
	}
}

func TestWideWrapAfterControls(t *testing.T) {
	s := newScreen(10, 4)
	defer s.close()
	for _, chunk := range []string{"a\u0301棋😊\x1b[3", "1m色\x1b[m\r\n", "👩‍🚀日\xe6", "\x9c\xac語", "\x1b]0;日本語\x07🇯🇵"} {
		writeScreen(t, s, chunk)
	}
	if p := s.vt.CursorPosition(); p.X != 2 || p.Y != 2 {
		t.Fatalf("cursor = %v, want (2,2)", p)
	}
	if c := s.vt.CellAt(0, 2); c.Content != "🇯🇵" || c.Width != 2 {
		t.Fatalf("flag after wrap = %+v", c)
	}
}

func TestWideWrapModes(t *testing.T) {
	for _, tc := range []struct {
		width      int
		text, a, b string
	}{
		{2, "界界", "界", "界"},
		{2, "a界", "a", "界"},
		{3, "abc界x", "abc", "界x"},
		{4, "ab界\r\nx", "ab界", "x"},
		{4, "ab界\rX", "Xb界", ""},
		{4, "ab界\x1b[1;2HX", "aX界", ""},
		{4, "ab👩‍🚀x", "ab👩‍🚀", "x"},
		{4, "ab界\x1b[31mx\x1b[m", "ab界", "\x1b[31mx\x1b[m"},
		{4, "\x1b[?1049habc界x", "abc", "界x"},
		{4, "\x1b[?7lab界x", "ab x", ""},
		{4, "\x1b[?7l\x1b[?7hab界x", "ab界", "x"},
		{6, "abcd界\r界x", "界xd界", ""},
	} {
		t.Run(tc.text, func(t *testing.T) {
			s := newScreen(tc.width, 2)
			defer s.close()
			writeScreen(t, s, tc.text)
			checkRows(t, s.lines(false), tc.a, tc.b)
		})
	}
}

func TestWideWrapHistory(t *testing.T) {
	s := newScreen(4, 2)
	defer s.close()
	writeScreen(t, s, "ab界abc界x")
	s.setScroll(true)
	s.scrollBy(1)
	checkRows(t, s.lines(false), "ab界", "abc")
	s.selStart(0, 0)
	s.setScroll(false)
	s.selTo(1, 3)
	if got := s.selText(); got != "ab界abc界x" {
		t.Fatalf("selected %q", got)
	}
}

func TestWideWrapShared(t *testing.T) {
	s := newScreen(4, 2)
	defer s.close()
	src := s.share(true)
	defer src.release()
	writeScreen(t, s, "abc\xe7")
	s.mu.Lock()
	src.pause(false)
	s.mu.Unlock()
	writeScreen(t, s, "\x95\x8c")
	checkRows(t, s.lines(false), "abc", "界")
	checkRows(t, src.Text(0).Lines, share.HiddenLine, share.HiddenLine)
}

func TestWideWrapAtScrollMargin(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		row        int
		want       string
	}{
		{"below", "\x1b[2;1Hwxyz\x1b[3;1Habc界", 1, "wxyz\n界c"},
		{"inside", "\x1b[2;1Habc界", 0, "abc界"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, prefix := range []string{"", "\x1b[?1049h"} {
				for _, chunk := range []string{"whole", "byte", "random"} {
					s := newScreen(4, 3)
					defer s.close()
					writeChunks(t, s, prefix+"\x1b[1;2r"+tc.text, chunk)
					s.selStart(tc.row, 0)
					s.selTo(tc.row+1, 3)
					if got := s.selText(); got != tc.want {
						t.Errorf("%q %s: got %q, want %q", prefix, chunk, got, tc.want)
					}
				}
			}
		})
	}
}

func TestWideWrapScrollPastEdge(t *testing.T) {
	for _, prefix := range []string{"\x1b[?1049h", "\x1b[2;3r\x1b[2;1H", "\x1b[?1049h\x1b[2;3r\x1b[2;1H"} {
		rows := 3
		if prefix == "\x1b[?1049h" {
			rows = 2
		}
		s := newScreen(4, rows)
		defer s.close()
		writeScreen(t, s, prefix+"abc界\r\nwxyz\r\nq")
		s.selStart(rows-2, 0)
		s.selTo(rows-1, 3)
		if got := s.selText(); got != "wxyz\nq" {
			t.Errorf("%q: selected %q", prefix, got)
		}
	}
}

func TestWideAfterReset(t *testing.T) {
	s := newScreen(4, 2)
	defer s.close()
	writeScreen(t, s, "\x1b[?7l\x1bcab界x")
	checkRows(t, s.lines(false), "ab界", "x")
}
