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
		{"ab界́x", "ab界́", "x"},
		{"abc界́x", "abc", "界́x"},
		{"ab👩‍🚀x", "ab👩‍🚀", "x"},
		{"ab🇯🇵x", "ab🇯🇵", "x"},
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

func TestWideWrapCursorAndHistory(t *testing.T) {
	s := newScreen(4, 2)
	defer s.close()
	writeScreen(t, s, "\x1b[5 qab🇯🇵")
	v := withCursor(s.lines(true)[0])
	if v.Content != "ab🇯🇵" || v.Cursor == nil || v.Cursor.X != 3 || !v.Cursor.Blink {
		t.Fatalf("line %q, cursor %+v", v.Content, v.Cursor)
	}
	writeScreen(t, s, "abc界x")
	s.setScroll(true)
	s.scrollBy(1)
	checkRows(t, s.lines(false), "ab🇯🇵", "abc")
	s.selStart(0, 0)
	s.setScroll(false)
	s.selTo(1, 3)
	if got := s.selText(); got != "ab🇯🇵abc界x" {
		t.Fatalf("selected %q", got)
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
		{4, "\x1b[?7l\x1bcab界x", "ab界", "x"},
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
		text, want string
		row        int
	}{
		{"\x1b[2;1Hwxyz\x1b[3;1Habc界", "wxyz\n界c", 1},
		{"\x1b[2;1Habc界", "abc界", 0},
		{"\x1b[2;3r\x1b[2;1Habc界\r\nwxyz\r\nq", "wxyz\nq", 1},
	} {
		t.Run(tc.text, func(t *testing.T) {
			for _, prefix := range []string{"", "\x1b[?1049h"} {
				for _, chunk := range []string{"whole", "byte", "random"} {
					s := newScreen(4, 3)
					defer s.close()
					writeChunks(t, s, prefix+"\x1b[1;2r"+tc.text, chunk)
					s.selStart(tc.row, 0)
					s.selTo(tc.row+1, 3)
					if got := s.selText(); got != tc.want {
						t.Errorf("%q %s: got %q, want %q", prefix+tc.text, chunk, got, tc.want)
					}
				}
			}
		})
	}
}
