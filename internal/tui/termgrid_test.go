package tui

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/share"
)

func checkGrid(t *testing.T, s *screen, w, h int) {
	t.Helper()
	if x, y := s.vt.Width(), s.vt.Height(); x != w || y != h {
		t.Fatalf("grid = %dx%d, want %dx%d", x, y, w, h)
	}
}

func TestScreenFitGrid(t *testing.T) {
	for _, tc := range []struct {
		name         string
		w, h, pushed int
		rows         []string
	}{
		{"narrower", 3, 4, 0, []string{"one", "two", "ab", "z!"}},
		{"shorter", 6, 2, 2, []string{"ab界", "z!"}},
		{"smaller", 3, 2, 2, []string{"ab", "z!"}},
		{"wider", 8, 4, 0, []string{"one", "two", "ab界", "z!"}},
		{"taller", 6, 5, 0, []string{"one", "two", "ab界", "z!", ""}},
		{"larger", 8, 5, 0, []string{"one", "two", "ab界", "z!", ""}},
		{"wider and shorter", 8, 2, 2, []string{"ab界", "z!"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScreen(6, 4)
			defer s.close()
			writeScreen(t, s, "one\r\ntwo\r\nab界\r\nz")
			s.selLine(0)
			seq, wake := s.Wait()
			s.resize(tc.w, tc.h)
			if w, h := s.size(); w != tc.w || h != tc.h || s.sel || s.anchored || s.seq == seq {
				t.Fatalf("resize to %dx%d: anchor %t, selected %t, seq %d", w, h, s.anchored, s.sel, s.seq)
			}
			select {
			case <-wake:
			default:
				t.Fatal("resize left waiter asleep")
			}
			if tc.w < 6 || tc.h < 4 {
				checkGrid(t, s, 6, 4)
			} else {
				checkGrid(t, s, tc.w, tc.h)
			}
			writeScreen(t, s, "!")
			checkGrid(t, s, tc.w, tc.h)
			checkRows(t, s.lines(false), tc.rows...)
			if s.added != tc.pushed || len(s.hist) != tc.pushed {
				t.Fatalf("added %d, history %d, want %d", s.added, len(s.hist), tc.pushed)
			}
			if tc.pushed > 0 {
				checkRows(t, s.tail(4), "one", "two", tc.rows[0], tc.rows[1])
			}
		})
	}
}

func TestScreenIgnoredResize(t *testing.T) {
	s := newScreen(6, 2)
	defer s.close()
	writeScreen(t, s, "text")
	s.selLine(0)
	seq, _ := s.Wait()
	for _, size := range [][2]int{{6, 2}, {0, 1}, {1, -1}} {
		s.resize(size[0], size[1])
		if w, h := s.size(); w != 6 || h != 2 || s.seq != seq || s.selText() != "text" {
			t.Fatalf("resize %v: %dx%d, seq %d, selection %q", size, w, h, s.seq, s.selText())
		}
	}
}

func TestScreenFitAlternate(t *testing.T) {
	s := newScreen(8, 4)
	defer s.close()
	writeScreen(t, s, "main\x1b[?1049h\x1b[H"+numbered(1, 4))
	s.resize(5, 2)
	checkGrid(t, s, 5, 2)
	checkRows(t, s.lines(false), "1", "2")
	writeScreen(t, s, "\x1b[?1049l")
	checkRows(t, s.tail(10), "main")
	if s.added != 0 {
		t.Fatalf("alternate resize added %d history rows", s.added)
	}
}

func TestScreenFitFinished(t *testing.T) {
	s := newScreen(6, 5)
	defer s.close()
	writeScreen(t, s, numbered(1, 4)+"\x1b[H")
	s.reserveStatus()
	s.resize(3, 3)
	checkGrid(t, s, 6, 5)
	checkRows(t, s.lines(false), "3", "4")
	s.resize(8, 6)
	checkGrid(t, s, 6, 5)
	checkRows(t, s.lines(false), "1", "2", "3", "4", "")
	writeScreen(t, s, "X")
	checkGrid(t, s, 8, 6)
	checkRows(t, s.lines(false), "X", "2", "3", "4", "", "")
}

func TestScreenFitInBand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newScreen(6, 4)
		defer s.close()
		var in strings.Builder
		s.connect(&in)
		writeScreen(t, s, numbered(1, 4)+ansi.SetModeInBandResize)
		s.resize(4, 2)
		checkGrid(t, s, 4, 2)
		checkRows(t, s.lines(false), "3", "4")
		checkRows(t, s.tail(4), "1", "2", "3", "4")
		synctest.Wait()
		want := ansi.InBandResize(4, 6, 0, 0) + ansi.InBandResize(2, 4, 0, 0)
		if got := in.String(); got != want {
			t.Fatalf("reports = %q, want %q", got, want)
		}
	})
}

func TestScreenFitShared(t *testing.T) {
	s := newScreen(8, 4)
	defer s.close()
	visible := s.share(false)
	defer visible.release()
	writeScreen(t, s, "one\r\ntwo")
	masked := s.share(true)
	defer masked.release()
	s.mu.Lock()
	masked.pause(false)
	s.mu.Unlock()
	writeScreen(t, s, "\r\nthree\r\nfour")
	checkRows(t, masked.Text(0).Lines, share.HiddenLine, share.HiddenLine, "three", "four")
	writeScreen(t, s, "\x1b[2;4r\x1b[4;5H")
	s.resize(6, 2)
	writeScreen(t, s, "!")
	if s.shareMargin != [2]shareMargins{} {
		t.Fatalf("margins = %+v", s.shareMargin)
	}
	got := visible.Text(0)
	if got.Cols != 6 || got.Rows != 2 || got.Screen != 2 {
		t.Fatalf("shared grid = %+v", got)
	}
	checkRows(t, got.Lines, "one", "two", "three", "four!")
	checkRows(t, masked.Text(0).Lines, share.HiddenLine, share.HiddenLine, share.HiddenLine, share.HiddenLine)
}
