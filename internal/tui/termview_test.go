package tui

import (
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestScreenCursorShapes(t *testing.T) {
	s := newScreen(6, 2)
	defer s.close()
	writeScreen(t, s, "abc\x1b[2G")
	for _, tc := range []struct {
		param string
		shape int
	}{
		{"1", 1}, {"0", 0}, {"2", 2}, {"3", 3}, {"4", 4},
		{"5", 5}, {"6", 6}, {"7", 0}, {"4", 4}, {"", 0},
	} {
		writeScreen(t, s, "\x1b["+tc.param+" q")
		if s.shape != tc.shape {
			t.Fatalf("shape for %q = %d, want %d", tc.param, s.shape, tc.shape)
		}
		checkRows(t, s.lines(true), "a"+cellMark(tc.shape)+"bc", "")
	}
	writeScreen(t, s, "\x1b[5 q\x1b[?25l")
	checkRows(t, s.lines(true), "abc", "")
	writeScreen(t, s, "\x1b[?25h")
	checkRows(t, s.lines(true), "a"+cellMark(5)+"bc", "")
	s.setScroll(true)
	checkRows(t, s.lines(true), "abc", "")
}

func TestScreenScrollAcrossWideRows(t *testing.T) {
	s := newScreen(6, 3)
	defer s.close()
	writeScreen(t, s, "old\r\nab界\r\nmid\r\ncd界\r\nend\r\n!")
	s.resize(3, 3)
	checkRows(t, s.lines(false), "cd", "end", "!")
	s.setScroll(true)
	for _, tc := range []struct {
		delta, offset int
		rows          []string
	}{
		{1, 1, []string{"mid", "cd", "end"}},
		{1, 2, []string{"ab", "mid", "cd"}},
		{9, 3, []string{"old", "ab", "mid"}},
		{-9, 0, []string{"cd", "end", "!"}},
	} {
		s.scrollBy(tc.delta)
		if pos := s.scrollPos(); !pos.on || pos.offset != tc.offset || pos.total != 3 || pos.page != 2 {
			t.Fatalf("scroll by %d: %t, offset %d, history %d, page %d", tc.delta, pos.on, pos.offset, pos.total, pos.page)
		}
		checkRows(t, s.lines(true), tc.rows...)
	}
	s.scrollBy(2)
	s.selLine(0)
	checkRows(t, s.tail(0))
	checkRows(t, s.tail(5), "ab界", "mid", "cd界", "end", "!")
}

func TestScreenSafeCell(t *testing.T) {
	link := uv.Link{URL: "https://example.com", Params: "id=1"}
	for _, tc := range []struct {
		input string
		width int
		want  string
	}{
		{"\x00", 1, "�"},
		{"x\x7f", 1, "�"},
		{"\u0378", 1, "�"},
		{"界\u0085", 2, "� "},
		{"\u2066界", 2, "� "},
		{"e\u0301", 1, "e\u0301"},
		{"\U000f0000", 2, "\U000f0000"},
	} {
		c := uv.Cell{Content: tc.input, Width: tc.width, Link: link, Style: uv.Style{Fg: ansi.Red}}
		want := c
		want.Content = tc.want
		safeCell(&c)
		if c != want {
			t.Errorf("safeCell(%q) = %+v, want %+v", tc.input, c, want)
		}
	}
	for _, bad := range []uv.Link{
		{URL: link.URL + "\x1b", Params: link.Params},
		{URL: link.URL, Params: "id=1\u0085"},
	} {
		c := uv.Cell{Content: "x", Width: 1, Link: bad}
		safeCell(&c)
		if c.Link != (uv.Link{}) || c.Content != "x" {
			t.Errorf("unsafe link %q: %+v", bad, c)
		}
	}
}

func TestScreenSafeRendering(t *testing.T) {
	s := newScreen(6, 2)
	defer s.close()
	c := uv.Cell{Content: "界\u202e", Width: 2, Link: uv.Link{URL: "https://example.com/\a"}}
	s.vt.SetCell(0, 0, &c)
	s.vt.SetCell(2, 0, &uv.Cell{Content: "x", Width: 1})
	checkRows(t, s.lines(false), "� x", "")
	writeScreen(t, s, "\r\nnext\r\nend")
	s.setScroll(true)
	s.scrollBy(1)
	checkRows(t, s.lines(true), "� x", "next")
	s.selLine(0)
	checkRows(t, s.tail(3), "� x", "next", "end")
	if got := s.cells(0)[0]; got != c {
		t.Fatalf("rendering changed history: %+v", got)
	}
}

func TestScreenCursorOverClippedCell(t *testing.T) {
	s := newScreen(6, 2)
	defer s.close()
	writeScreen(t, s, "ab界")
	s.resize(3, 2)
	checkRows(t, s.lines(true), "ab"+cellMark(0)+" ", "")
}

func TestScreenReserveWhileScrolling(t *testing.T) {
	s := newScreen(6, 3)
	defer s.close()
	writeScreen(t, s, numbered(1, 4))
	s.setScroll(true)
	s.reserveStatus()
	checkRows(t, s.lines(true), "3", "4")
	s.scrollBy(1)
	s.reserveStatus()
	checkRows(t, s.lines(true), "2", "3")
}

func TestScreenScrollPositionAfterResizeAndExit(t *testing.T) {
	s := newScreen(8, 5)
	defer s.close()
	writeScreen(t, s, numbered(1, 8))
	check := func(wantOn bool, wantOffset, wantTotal, wantPage int) {
		t.Helper()
		pos := s.scrollPos()
		if pos.on != wantOn || pos.offset != wantOffset || pos.total != wantTotal || pos.page != wantPage {
			t.Fatalf("scroll position = %t %d/%d page %d, want %t %d/%d page %d",
				pos.on, pos.offset, pos.total, pos.page, wantOn, wantOffset, wantTotal, wantPage)
		}
	}
	s.setScroll(true)
	check(true, 0, 3, 4)
	s.resize(8, 3)
	check(true, 2, 5, 2)
	s.reserveStatus()
	check(true, 3, 6, 1)
	s.resize(8, 1)
	check(true, 4, 7, 1)
	s.scrollBy(-10)
	s.resize(8, 5)
	check(true, 0, 4, 3)
	s.resize(8, 1)
	check(true, 3, 7, 1)
	s.setScroll(false)
	s.resize(8, 8)
	check(false, 0, 3, 6)
	s.resize(8, 1)
	check(false, 4, 7, 1)
}
