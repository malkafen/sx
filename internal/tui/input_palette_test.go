package tui

import (
	"image/color"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestInputPlaceholderPalette(t *testing.T) {
	old := profile
	t.Cleanup(func() { profile = old })
	for _, tc := range []struct {
		profile colorprofile.Profile
		colour  color.Color
	}{
		{colorprofile.ANSI, ansi.BrightBlack},
		{colorprofile.ANSI256, ansi.IndexedColor(240)},
		{colorprofile.TrueColor, ansi.IndexedColor(240)},
		{colorprofile.Ascii, nil},
	} {
		profile = tc.profile
		in := newInput()
		in.Placeholder = "type"
		in.Prompt = ""
		in.SetWidth(12)
		for range 2 {
			got := strings.ReplaceAll(inputView(in), cellMark(0), "")
			checkPlaceholder(t, got, tc.colour)
			in.Focus()
		}
	}
}

func checkPlaceholder(t *testing.T, got string, colour color.Color) {
	t.Helper()
	buf := uv.NewScreenBuffer(12, 1)
	uv.NewStyledString(got).Draw(buf, buf.Bounds())
	for x, r := range "type" {
		cell := buf.CellAt(x, 0)
		if cell.Content != string(r) || cell.Style.Fg != colour {
			t.Errorf("column %d: got %q with foreground %v, want %q with %v", x, cell.Content, cell.Style.Fg, string(r), colour)
		}
	}
}
