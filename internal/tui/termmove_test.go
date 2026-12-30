package tui

import "testing"

func TestSelectionMovedWraps(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		row, col   int
		want       string
	}{
		{"alternate scroll", "\x1b[?1049h\x1b[4;1H01234TAIL", 2, 1, "1234TAIL"},
		{"insert line", "one\r\n01234TAIL\x1b[H\x1b[L", 1, 0, "one\n0123"},
		{"delete line", "one\r\ntwo\r\n01234TAIL\x1b[2;1H\x1b[M", 1, 1, "1234TAIL"},
		{"scroll up", "\x1b[?1049h\x1b[3;1H01234TAIL\x1b[S", 1, 1, "1234TAIL"},
		{"scroll down", "\x1b[?1049h01234TAIL\x1b[T", 1, 1, "1234TAIL"},
		{"index", "\x1b[?1049h\x1b[3;1H01234TAIL\n", 1, 1, "1234TAIL"},
		{"alternate multi-row", "\x1b[?1049h\x1b[4;1Habcdefghijklmnopqrst01234TAIL", 2, 1, "1234TAIL"},
		{"insert two lines", "01234TAIL\x1b[H\x1b[2L", 2, 1, "1234TAIL"},
		{"index escape", "\x1b[?1049h\x1b[3;1H01234TAIL\x1bD", 1, 1, "1234TAIL"},
		{"alternate region", "\x1b[?1049h\x1b[2;3r\x1b[3;1H01234TAIL", 1, 1, "1234TAIL"},
		{"main region", "\x1b[2;3r\x1b[3;1H01234TAIL", 1, 1, "1234TAIL"},
		{"above region", "\x1b[?1049h\x1b[3;4r\x1b[H01234TAIL", 0, 1, "1234TAIL"},
		{"move above region", "\x1b[3;4r\x1b[H01234TAIL\x1b[4;1H\n", 0, 1, "1234TAIL"},
		{"move below region", "\x1b[1;2r\x1b[3;1H01234TAIL\x1b[2;1H\n", 2, 1, "1234TAIL"},
		{"repeat", "\x1b[?1049h\x1b[2;1H01234TAIL\x1b[4;5Hx\x1b[b", 0, 0, "01234TAIL"},
		{"repeat twice", "\x1b[?1049h\x1b[3;1H01234TAILx\x1b[6b", 0, 0, "01234TAIL"},
		{"repeat many", "\x1b[?1049hx\x1b[40b", 1, 0, "xxxxxxxxx"},
		{"fixed header", "\x1b[3;4r\x1b[Habcdefghijklmnopqrstuvwxy", 0, 0, "abcdefghi"},
		{"alternate header", "\x1b[?1049h\x1b[3;4r\x1b[Habcdefghijklmnopqrstuvwxy", 0, 0, "abcdefghi"},
		{"reverse index", "\x1b[?1049h01234TAIL\x1b[H\x1bM", 1, 1, "1234TAIL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, chunk := range []string{"whole", "byte", "random"} {
				s := newScreen(5, 4)
				defer s.close()
				writeChunks(t, s, tc.text, chunk)
				s.selStart(tc.row, tc.col)
				s.selTo(tc.row+1, 3)
				if got := s.selText(); got != tc.want {
					t.Errorf("%s: got %q, want %q", chunk, got, tc.want)
				}
			}
		})
	}
}

func TestAlternateWrapKeepsCluster(t *testing.T) {
	s := newScreen(5, 4)
	defer s.close()
	writeScreen(t, s, "\x1b[?1049h\x1b[4;1Habcd\u0301eTAIL")
	checkRows(t, s.lines(false), "", "", "abcd\u0301e", "TAIL")
}

func TestSelectionScrollPastHeader(t *testing.T) {
	for _, chunk := range []string{"whole", "byte", "random"} {
		s := newScreen(5, 4)
		defer s.close()
		writeChunks(t, s, "HEAD\x1b[2;3r\x1b[2;1H01234TAIL\n", chunk)
		s.setScroll(true)
		s.scrollBy(1)
		s.selStart(0, 0)
		s.selTo(1, 4)
		if got := s.selText(); got != "01234\nHEAD" {
			t.Errorf("%s: got %q", chunk, got)
		}
	}
}

func TestSelectionRegionHistory(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"01234TAIL\n\n", "01234TAIL"},
		{"01234TAIL\n\x1b[2;5H\x1b[J\x1b[3;1H\n", "01234TAIL"},
		{"01234TAIL\n\x1b[2;5H\x1b[K\x1b[3;1H\n", "01234TAIL"},
		{"01234TAIL\n\x1b[2;1H\x1b[J\x1b[3;1H\n", "01234\n"},
		{"01234TAIL\n\x1b[J\n", "01234TAIL"},
		{"01234TAIL\n\x1b[?1049h\x1b[?69h\x1b[2;5s\x1b[S\x1b[?1049l\n", "01234TAIL"},
		{"01234TAIL\x1b[2S", "01234TAIL"},
		{"abcdefghijklmnopqrst", "abcdefghij"},
		{"01234TAIL\n\x1b[2;1H\x1b[L\x1b[S", "01234\n"},
	} {
		for _, chunk := range []string{"whole", "byte", "random"} {
			s := newScreen(5, 4)
			defer s.close()
			writeChunks(t, s, "HEAD\x1b[2;3r\x1b[2;1H"+tc.text, chunk)
			s.setScroll(true)
			s.scrollBy(2)
			s.selStart(0, 0)
			s.selTo(1, 4)
			if got := s.selText(); got != tc.want {
				t.Errorf("%q %s: got %q, want %q", tc.text, chunk, got, tc.want)
			}
		}
	}
}

func TestSelectionPartialScroll(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"abcd", "01234TAIL"},
		{"ééé", "01234TAIL"},
		{"x\x1b[2b", "01234TAIL"},
		{"x\x1b[6b", "0AIL\nTxxxx"},
		{"\x1b[2;1Habcdefghijklmnop", "aghij\nflmno"},
		{"abcdefgh", "0AIL\nTbcde"},
	} {
		for _, prefix := range []string{"", "\x1b[?1049h"} {
			for _, chunk := range []string{"whole", "byte", "random"} {
				s := newScreen(5, 4)
				defer s.close()
				writeChunks(t, s, prefix+"\x1b[2;1H01234TAIL\x1b[?69h\x1b[2;5s\x1b[4;1H"+tc.text, chunk)
				s.selStart(1, 0)
				s.selTo(2, 4)
				if got := s.selText(); got != tc.want {
					t.Errorf("%q %q %s: got %q, want %q", prefix, tc.text, chunk, got, tc.want)
				}
			}
		}
	}
}

func TestSelectionCrossesScrollMargin(t *testing.T) {
	for _, tc := range []struct{ prefix, move string }{
		{"\x1b[?1049h", "\x1b[S"},
		{"\x1b[?1049h", "\x1b[3;1H\n"},
		{"\x1b[?1049h", "\x1b[3;1H\x1bD"},
		{"\x1b[?1049h", "\x1b[2;1H\x1b[M"},
		{"", "\x1b[2;1H\x1b[M"},
	} {
		for _, chunk := range []string{"whole", "byte", "random"} {
			s := newScreen(5, 4)
			defer s.close()
			writeChunks(t, s, tc.prefix+"\x1b[3;1H01234TAIL\x1b[1;3r"+tc.move+"\x1b[3;1Hnew", chunk)
			s.selStart(1, 0)
			s.selTo(2, 3)
			if got := s.selText(); got != "01234\nnew" {
				t.Errorf("%q %q %s: got %q", tc.prefix, tc.move, chunk, got)
			}
		}
	}
}

func TestSelectionPartialScrollDamage(t *testing.T) {
	s := newScreen(5, 4)
	defer s.close()
	writeScreen(t, s, "A\x1b[?69h\x1b[2;5s\x1b[4;1Habcd")
	if rows := s.vt.Touched(); len(rows) == 0 || rows[0] == nil || rows[0].FirstCell != 0 {
		t.Fatal("writing on the bottom row lost the first cell's damage")
	}
	writeScreen(t, s, "efgh")
	if rows := s.vt.Touched(); len(rows) == 0 || rows[0] == nil || rows[0].FirstCell != 0 || rows[0].LastCell != 5 {
		t.Fatal("partial scroll did not preserve and extend the damaged area")
	}
}

func TestSelectionShiftBelowWrap(t *testing.T) {
	for _, prefix := range []string{"", "\x1b[?1049h"} {
		s := newScreen(5, 4)
		defer s.close()
		writeScreen(t, s, prefix+"01234TAIL\r\nabcde\x1b[?69h\x1b[2;5s\x1b[2;2H\x1b[M")
		s.selStart(0, 0)
		s.selTo(1, 4)
		if got := s.selText(); got != "01234\nTbcde" {
			t.Errorf("%q: selected %q", prefix, got)
		}
	}
}

func TestSelectionOutsideHorizontalMargins(t *testing.T) {
	for _, op := range []string{"\x1b[L", "\x1b[M", "\x1bM", "\x1b[4;1H\n", "\x1b[4;1H\x1bD"} {
		for _, prefix := range []string{"", "\x1b[?1049h"} {
			s := newScreen(5, 4)
			defer s.close()
			writeScreen(t, s, prefix+"01234TAIL\x1b[?69h\x1b[2;5s\x1b[1;4r\x1b[1;1H"+op)
			s.selStart(0, 0)
			s.selTo(1, 4)
			if got := s.selText(); got != "01234TAIL" {
				t.Errorf("%q %q: selected %q", prefix, op, got)
			}
		}
	}
}

func TestSelectionBelowOversizedScroll(t *testing.T) {
	for _, chunk := range []string{"whole", "byte", "random"} {
		s := newScreen(5, 6)
		defer s.close()
		writeChunks(t, s, "\x1b[4;1H01234TAIL\x1b[2;3r\x1b[99S", chunk)
		s.selStart(3, 0)
		s.selTo(4, 3)
		if got := s.selText(); got != "01234TAIL" {
			t.Errorf("%s: selected %q", chunk, got)
		}
	}
}

func TestScreenFirstWrittenRow(t *testing.T) {
	const long = "abcdefghijklmnopqrstuvwxy"
	for _, tc := range []struct {
		name, setup, text string
		op                shareOp
		first             int
	}{
		{"main", "\x1b[4;1H", "abcdef", shareStable, 5},
		{"alternate without scroll", "\x1b[?1049h\x1b[4;1H", "abc", shareMove, 5},
		{"alternate scroll", "\x1b[?1049h\x1b[4;1H", "abcdef", shareMove, 4},
		{"alternate repeat", "\x1b[?1049h\x1b[4;1Hx\x1b[8", "b", shareRepeat, 4},
		{"alternate header", "\x1b[?1049h\x1b[2;4r\x1b[3;1H", long, shareMove, 3},
		{"partial width", "\x1b[?69h\x1b[2;5s\x1b[H", long, shareMove, 5},
		{"short scroll", "\x1b[2;4r\x1b[4;1H", "abcdef", shareMove, 5},
		{"fixed header", "\x1b[2;3r\x1b[3;1H", long, shareMove, 7},
		{"no header", "\x1b[1;3r\x1b[3;1H", long, shareMove, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScreen(5, 4)
			defer s.close()
			writeScreen(t, s, numbered(1, 6)+tc.setup)
			emulating.Lock()
			defer emulating.Unlock()
			s.mu.Lock()
			defer s.mu.Unlock()
			top := s.added + s.vt.ScrollbackLen()
			y := s.vt.CursorPosition().Y
			if got := s.writeRows([]byte(tc.text), top, y, tc.op); got != tc.first {
				t.Fatalf("first row = %d, want %d", got, tc.first)
			}
		})
	}
}
