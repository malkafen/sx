package tui

import (
	"math"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/malkafen/sx/internal/share"
)

// Screen-only reads follow the live viewport. Incremental history reads
// need the retained grid so resizing cannot advance the next line number.
func (s *screen) textRows(t *share.Text, from int, private map[int]bool) {
	offset := 0
	if from == math.MaxInt {
		t.Cols, t.Rows = s.cols, s.viewRows()
		top := s.liveTop()
		offset = top - s.added
		t.First, t.Screen = top, top
	}
	line := make(uv.Line, t.Cols)
	start := len(t.Lines)
	for y := range t.Rows {
		row := y + offset
		s.drawLiveRow(line, row)
		t.Lines = append(t.Lines, sharedText(line, private[s.shareRow(row)]))
	}
	for len(t.Lines) > start && t.Lines[len(t.Lines)-1] == "" {
		t.Lines = t.Lines[:len(t.Lines)-1]
	}
	pos := s.vt.CursorPosition()
	y := pos.Y - offset
	if !s.vt.CursorHidden() && y >= 0 && y < t.Rows {
		t.CurX, t.CurY = min(pos.X, t.Cols-1), y
	}
}

func sharedText(line uv.Line, private bool) string {
	text := plainLine(line)
	if private && text != "" {
		return share.HiddenLine
	}
	return text
}
