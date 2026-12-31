package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestLinkCursorColumn(t *testing.T) {
	s := newScreen(12, 2)
	defer s.close()
	const dst = "https://example.com/М123?x=%20"
	writeScreen(t, s, "\x1b]8;id=М;"+dst+"\x1b\\\rX\x1b]8;;\x1b\\")
	row := s.lines(true)[0]
	before, _, found := strings.Cut(row, cellMark(0))
	if !found || ansi.StringWidth(before) != 1 || ansi.Strip(before) != "X" {
		t.Errorf("cursor after link: got %q, want column 1", row)
	}
	if !strings.Contains(row, "https://example.com/%D0%9C123?x=%20") || s.vt.CellAt(0, 0).Link.URL != dst {
		t.Errorf("link target changed: %q", row)
	}
}
