package tui

import (
	"fmt"
	"maps"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

func TestScreenPrintRuns(t *testing.T) {
	for _, tc := range []struct {
		name   string
		writes []string
		rows   []string
		wraps  map[int]int
		text   string
	}{
		{"across rows", []string{"abcdefghi"}, []string{"abcd", "efgh", "i"}, map[int]int{0: 4, 1: 4}, "abcdefghi"},
		{"pending wrap", []string{"abcd", "efgh", "i"}, []string{"abcd", "efgh", "i"}, map[int]int{0: 4, 1: 4}, "abcdefghi"},
		{"split CSI and rune", []string{"ab\xe7", "\x95", "\x8c\r\n\x1b[3", "1mx\x1b[m\r", "\ny"},
			[]string{"ab界", "\x1b[31mx\x1b[m", "y"}, nil, "ab界\nx\ny"},
		{"carriage return and line feed", []string{"abcd\rX\nY\r\nz"}, []string{"Xbcd", " Y", "z"}, nil, "Xbcd\n Y\nz"},
		{"alternate", []string{"\x1b[?1049h1234", "56789"}, []string{"1234", "5678", "9"}, map[int]int{0: 4, 1: 4}, "123456789"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScreen(4, 3)
			defer s.close()
			for _, text := range tc.writes {
				writeScreen(t, s, text)
			}
			checkRows(t, s.lines(false), tc.rows...)
			active, other := s.wrapped, s.altWrap
			if s.alt() {
				active, other = other, active
			}
			if !maps.Equal(active, tc.wraps) || len(other) != 0 {
				t.Fatalf("wraps = %v, inactive = %v, want %v", active, other, tc.wraps)
			}
			s.selStart(0, 0)
			s.selTo(2, 3)
			if got := s.selText(); got != tc.text {
				t.Fatalf("selection = %q, want %q", got, tc.text)
			}
		})
	}
}

func TestScreenIndexAtBottom(t *testing.T) {
	for _, alt := range []bool{false, true} {
		s := newScreen(6, 2)
		defer s.close()
		src := s.share(false)
		defer src.release()
		if alt {
			writeScreen(t, s, "\x1b[?1049h")
		}
		writeScreen(t, s, "one\r\ntwo\r\x1bDthree")
		checkRows(t, s.lines(false), "two", "three")
		if alt {
			checkRows(t, src.Text(0).Lines, "two", "three")
		} else {
			checkRows(t, src.Text(0).Lines, "one", "two", "three")
		}
	}
}

func TestScreenWrapEviction(t *testing.T) {
	s := newScreen(4, 2)
	defer s.close()
	src := s.share(true)
	defer src.release()
	writeScreen(t, s, "abcdX\r\n")
	s.mu.Lock()
	src.pause(false)
	s.mu.Unlock()
	writeScreen(t, s, strings.Repeat("abcdX\r\n", histMax/2+1)+"end")
	first := s.added - len(s.hist)
	if len(s.hist) != histMax || first != 3 || s.head != 3 {
		t.Fatalf("history length %d, first %d, head %d", len(s.hist), first, s.head)
	}
	if len(src.private) != 0 || len(s.wrapped) != histMax/2 {
		t.Fatalf("private %v, %d wraps", src.private, len(s.wrapped))
	}
	for l := first + 1; l < s.added; l += 2 {
		if s.wrapped[l] != 4 {
			t.Fatalf("wrap at %d = %d", l, s.wrapped[l])
		}
	}
	s.setScroll(true)
	s.scrollBy(histMax)
	checkRows(t, s.lines(false), "X", "abcd")
	checkRows(t, s.tail(3), "abcd", "X", "end")
}

func TestScreenWriteChunks(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"main", "abcdefghi\r\n\x1b[31mab界xyZ\x1b[m\r\n1234567890123\r\nend"},
		{"overflow", strings.Repeat("abcdefg\r\n", histMax/2+2) + "end"},
		{"controls", "\x1b]0;title\x1b\\1234567\r\n2\r\n3\r\x1bD4\r\n\x1b[32mé界\x1b[m"},
		{"alternate", "1\r\n2\r\n3\r\n4\x1b[?1049h\x1b[Habc界xy\r\nz"},
		{"return", "abcdefg\x1b[?1049h\x1b[H12345678\r\n9\r\n0\x1b[?1049lhi"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := newScreen(6, 3)
			defer want.close()
			writeScreen(t, want, tc.text)
			for _, shared := range []bool{false, true} {
				for _, chunk := range []string{"whole", "byte", "random"} {
					t.Run(fmt.Sprintf("shared=%t/%s", shared, chunk), func(t *testing.T) {
						checkWriteChunks(t, want, tc.text, chunk, shared)
					})
				}
			}
		})
	}
}

func checkWriteChunks(t *testing.T, want *screen, text, chunk string, shared bool) {
	t.Helper()
	s := newScreen(6, 3)
	defer s.close()
	var src *sharedScreen
	if shared {
		src = s.share(false)
		defer src.release()
	}
	writeChunks(t, s, text, chunk)
	compareOutput(t, s, want)
	if shared {
		checkRows(t, src.Text(0).Lines, want.Text(0).Lines...)
	}
}

func writeChunks(t *testing.T, s *screen, text, chunk string) {
	t.Helper()
	r := rand.New(rand.NewSource(42))
	for len(text) > 0 {
		n := len(text)
		switch chunk {
		case "byte":
			n = 1
		case "random":
			n = min(n, 1+r.Intn(7))
		}
		writeScreen(t, s, text[:n])
		text = text[n:]
	}
}

func compareOutput(t *testing.T, got, want *screen) {
	t.Helper()
	checkRows(t, got.lines(true), want.lines(true)...)
	if got.added != want.added || got.head != want.head || len(got.hist) != len(want.hist) {
		t.Fatalf("added/head/length = %d/%d/%d, want %d/%d/%d", got.added, got.head, len(got.hist), want.added, want.head, len(want.hist))
	}
	for i, line := range got.hist {
		if !reflect.DeepEqual(line, want.hist[i]) {
			t.Fatalf("history[%d] = %v, want %v", i, line, want.hist[i])
		}
	}
	if !maps.Equal(got.wrapped, want.wrapped) || !maps.Equal(got.altWrap, want.altWrap) {
		t.Fatalf("wraps = %v/%v, want %v/%v", got.wrapped, got.altWrap, want.wrapped, want.altWrap)
	}
	for _, s := range []*screen{got, want} {
		s.setScroll(true)
		s.scrollBy(histMax)
		s.selStart(0, 0)
		s.setScroll(false)
		s.selTo(s.rows-1, s.cols-1)
	}
	if a, b := got.selText(), want.selText(); a != b {
		t.Fatalf("selection = %q, want %q", a, b)
	}
	checkRows(t, got.lines(false), want.lines(false)...)
	got.selClear()
	want.selClear()
}
