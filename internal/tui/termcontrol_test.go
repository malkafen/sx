package tui

import (
	"encoding/base64"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeScreen(t testing.TB, s *screen, text string) {
	t.Helper()
	if n, err := s.Write([]byte(text)); n != len(text) || err != nil {
		t.Fatalf("Write returned %d, %v for %d bytes", n, err, len(text))
	}
}

func checkRows(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %q, want %q", got, want)
	}
}

func TestScreenMinimumSize(t *testing.T) {
	s := newScreen(-2, 0)
	defer s.close()
	if w, h := s.size(); w != 1 || h != 1 || s.vt.Width() != 1 || s.vt.Height() != 1 {
		t.Fatalf("view %dx%d, grid %dx%d", w, h, s.vt.Width(), s.vt.Height())
	}
	writeScreen(t, s, "x")
	checkRows(t, s.lines(false), "x")
}

func TestScreenClipboardSequence(t *testing.T) {
	s := newScreen(8, 2)
	defer s.close()
	large := strings.Repeat("x", 1<<20)
	encode := func(text string) string {
		return "52;c;" + base64.StdEncoding.EncodeToString([]byte(text))
	}
	writeScreen(t, s, "\x1b]52;c;YQ==\a")
	s.osc52 = false
	at := s.clipAt
	writeScreen(t, s, "\x1b]52;c;Yg==\a")
	if s.clipboard != "a" || s.clipAt != at {
		t.Fatalf("disabled copy changed clipboard to %q at %d", s.clipboard, s.clipAt)
	}
	s.osc52 = true
	for _, tc := range []struct {
		name, data, want string
	}{
		{"unpadded", "52;cpsq01234567;Yg", "b"},
		{"missing part", "52;c", ""},
		{"wrong command spelling", "052;c;Yg==", ""},
		{"bad selector", "52;c8;Yg==", ""},
		{"empty", "52;c;", ""},
		{"query", "52;c;?", ""},
		{"invalid base64", "52;c;Y!==", ""},
		{"nonzero padding bits", "52;c;YR==", ""},
		{"default selector", "52;;YWI", "ab"},
		{"at limit", encode(large), large},
		{"over decoded limit", encode(large + "x"), ""},
		{"over encoded limit", encode(large + "xxx"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, at := s.clipboard, s.clipAt
			writeScreen(t, s, "\x1b]"+tc.data+"\a")
			if tc.want == "" {
				if s.clipboard != text || s.clipAt != at {
					t.Fatalf("rejected copy changed %d bytes at %d to %d at %d", len(text), at, len(s.clipboard), s.clipAt)
				}
			} else if s.clipboard != tc.want || s.clipAt <= at || s.clipAt != clipSeq.Load() {
				t.Fatalf("copy = %d bytes at %d, want %d bytes after %d", len(s.clipboard), s.clipAt, len(tc.want), at)
			}
		})
	}
}

func TestScreenEraseWraps(t *testing.T) {
	for _, tc := range []struct {
		name, erase string
		want        []string
		wraps       map[int]int
	}{
		{"display", "\x1b[2J", []string{"abcd", "e", "fghi", "j"}, map[int]int{0: 4, 2: 4}},
		{"display and pending history", "\x1b[3J", []string{"abcd"}, map[int]int{0: 4}},
		{"line", "\x1b[2;1H\x1b[2K", []string{"abcd", "e", "", "", "j"}, map[int]int{0: 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScreen(4, 3)
			defer s.close()
			writeScreen(t, s, "abcde\r\n\r\n")
			writeScreen(t, s, "fghij"+tc.erase)
			checkRows(t, s.tail(10), tc.want...)
			if !maps.Equal(s.wrapped, tc.wraps) {
				t.Fatalf("wraps = %v, want %v", s.wrapped, tc.wraps)
			}
		})
	}
}

func TestScreenAlternateEraseWraps(t *testing.T) {
	for _, erase := range []string{"\x1b[2J", "\x1b[3J", "\x1b[H\x1b[K"} {
		s := newScreen(4, 3)
		defer s.close()
		writeScreen(t, s, "abcde\x1b[?1049h\x1b[H12345")
		if !maps.Equal(s.altWrap, map[int]int{0: 4}) {
			t.Fatalf("before %q: %v", erase, s.altWrap)
		}
		writeScreen(t, s, erase)
		if len(s.altWrap) != 0 || !maps.Equal(s.wrapped, map[int]int{0: 4}) {
			t.Fatalf("after %q: main %v, alt %v", erase, s.wrapped, s.altWrap)
		}
		if strings.HasSuffix(erase, "K") {
			checkRows(t, s.lines(false), "", "5", "")
		} else {
			checkRows(t, s.lines(false), "", "", "")
		}
		writeScreen(t, s, "\x1b[?1049l")
		checkRows(t, s.tail(5), "abcd", "e")
	}
}

func TestScreenShareMargins(t *testing.T) {
	s := newScreen(8, 5)
	defer s.close()
	vertical := shareMargins{vertical: true}
	both := shareMargins{vertical: true, horizontal: true}
	none := shareMargins{}
	for _, tc := range []struct {
		seq       string
		main, alt shareMargins
	}{
		{"\x1b[2;6s", none, none},
		{"\x1b[2;4r", vertical, none},
		{"\x1b[4;3r", vertical, none},
		{"\x1b[r", none, none},
		{"\x1b[2r", vertical, none},
		{"\x1b[1;5r", none, none},
		{"\x1b[;4r", vertical, none},
		{"\x1b[0;9r", none, none},
		{"\x1b[2;0r\x1b[?69h\x1b[2;6s", both, none},
		{"\x1b[4;4s", both, none},
		{"\x1b[s", vertical, none},
		{"\x1b[;7s", both, none},
		{"\x1b[1;8s", vertical, none},
		{"\x1b[2s", both, none},
		{"\x1b[0;9s", vertical, none},
		{"\x1b[2;0s\x1b[?1049h", both, none},
		{"\x1b[2;3r", both, vertical},
		{"\x1b[2;7s", both, both},
		{"\x1bc", none, none},
	} {
		writeScreen(t, s, tc.seq)
		if want := [2]shareMargins{tc.main, tc.alt}; s.shareMargin != want {
			t.Fatalf("after %q: margins = %+v, want %+v", tc.seq, s.shareMargin, want)
		}
	}
}

func TestScreenStatusReply(t *testing.T) {
	s := newScreen(5, 3)
	defer s.close()
	writeScreen(t, s, "ab\x1b[5")
	writeScreen(t, s, "n\x1b[6n")
	for _, want := range []string{"\x1b[0n", "\x1b[1;3R"} {
		select {
		case got := <-s.q:
			if string(got) != want {
				t.Fatalf("reply %q, want %q", got, want)
			}
		case <-time.After(waitLimit):
			t.Fatal("missing reply")
		}
	}
}
