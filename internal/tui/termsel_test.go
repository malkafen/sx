package tui

import (
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestScreenWordAtWideCell(t *testing.T) {
	s := newScreen(10, 2)
	defer s.close()
	writeScreen(t, s, " a界b  c")
	for _, col := range []int{2, 3} {
		if !s.selWord(0, col) || s.anc != (spot{0, 1}) || s.hd != (spot{0, 4}) || s.selText() != "a界b" {
			t.Fatalf("column %d selected %v to %v: %q", col, s.anc, s.hd, s.selText())
		}
	}
	for _, col := range []int{-1, 0, 5, 9, 10} {
		s.selLine(0)
		if s.selWord(0, col) || s.anchored || s.hasSel() {
			t.Fatalf("column %d kept selection %q", col, s.selText())
		}
	}
	if !blank(uv.Line{{}, {}}, 1) || !blank(uv.Line{{}}, 0) {
		t.Fatal("empty cell treated as a word")
	}
}

func TestScreenBackwardSelection(t *testing.T) {
	s := newScreen(6, 3)
	defer s.close()
	writeScreen(t, s, "a界b  next  \r\nend  ")
	s.selStart(0, 5)
	s.selTo(0, 2)
	if got := s.selText(); got != "界b" {
		t.Fatalf("backward within one row: %q", got)
	}
	s.selStart(2, 5)
	s.selTo(0, 2)
	if got := s.selText(); got != "界b  next\nend" {
		t.Fatalf("backward across rows: %q", got)
	}
	writeScreen(t, s, "\r\n4\r\n5\r\n6")
	if got := s.selText(); got != "界b  next\nend" {
		t.Fatalf("backward in history: %q", got)
	}
	s.setScroll(true)
	s.scrollBy(3)
	s.selLine(0)
	if got := s.selText(); got != "a界b" {
		t.Fatalf("physical row: %q", got)
	}
	s.selStart(0, 5)
	s.selTo(1, 3)
	if got := s.selText(); got != " next" {
		t.Fatalf("from trimmed wrap padding: %q", got)
	}
}

func TestScreenAlternateSelection(t *testing.T) {
	s := newScreen(5, 3)
	defer s.close()
	writeScreen(t, s, "abcdef\x1b[?1049h\x1b[Hab\r\n12345xyz")
	s.selStart(0, 0)
	s.selTo(2, 4)
	if got := s.selText(); got != "ab\n12345xyz" {
		t.Fatalf("alternate wraps: %q", got)
	}
	s.selLine(1)
	if got := s.selText(); got != "12345" {
		t.Fatalf("alternate row: %q", got)
	}
	writeScreen(t, s, "\x1b[?1049l")
	if s.hasSel() || s.anchored || len(s.altWrap) != 0 {
		t.Fatal("alternate selection or wraps survived the switch")
	}
	s.selStart(0, 0)
	s.selTo(1, 4)
	if got := s.selText(); got != "abcdef" {
		t.Fatalf("main wraps: %q", got)
	}
}

func TestScreenSelectionEvicted(t *testing.T) {
	s := newScreen(6, 2)
	defer s.close()
	writeScreen(t, s, "first\r\nsecond")
	s.selLine(0)
	writeScreen(t, s, "\r\n"+numbered(1, histMax))
	if got := s.selText(); got != "first" {
		t.Fatalf("oldest selection: %q", got)
	}
	writeScreen(t, s, "\r\nlast")
	if got := s.selText(); got != "" || s.cells(0) != nil || s.cells(s.added+s.rows) != nil {
		t.Fatalf("evicted selection = %q, first = %d", got, s.added-len(s.hist))
	}
	if got := plainLine(s.cells(1)); got != "second" {
		t.Fatalf("new oldest line = %q", got)
	}
}

func TestScreenMarkStyles(t *testing.T) {
	s := newScreen(7, 1)
	defer s.close()
	writeScreen(t, s, "a界\x1b[7;31;44mR\x1b[mz")
	s.selStart(0, 5)
	s.selTo(0, 2)
	line := s.cells(0)
	line[5] = uv.Cell{}
	s.mark(line, 0)
	if line[0].Style.Bg != nil || line[1].Style.Bg != selBg || !line[2].IsZero() {
		t.Fatalf("wide highlight: %+v", line[:3])
	}
	if st := line[3].Style; st.Fg != selBg || st.Bg != ansi.Blue || st.Attrs != uv.AttrReverse {
		t.Fatalf("reversed highlight: %+v", st)
	}
	if line[4].Style.Bg != selBg || line[5].Content != " " || line[5].Width != 1 || line[5].Style.Bg != selBg || line[6].Style.Bg != nil {
		t.Fatalf("end of highlight: %+v", line[4:])
	}
	if got := s.selText(); got != "界Rz" {
		t.Fatalf("selected text: %q", got)
	}
}

func TestScreenSelectionEmptyCell(t *testing.T) {
	s := newScreen(6, 2)
	defer s.close()
	writeScreen(t, s, "axb")
	s.vt.SetCell(1, 0, &uv.Cell{})
	s.selLine(0)
	if got := s.selText(); got != "a b" {
		t.Fatalf("selection with an empty cell = %q", got)
	}
}
