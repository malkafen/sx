package tui

import (
	"image/color"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/lipgloss"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func TestInputPlaceholderPalette(t *testing.T) {
	old := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })
	for _, tc := range []struct {
		profile termenv.Profile
		colour  color.Color
	}{
		{termenv.ANSI, ansi.BrightBlack},
		{termenv.ANSI256, ansi.IndexedColor(240)},
		{termenv.TrueColor, ansi.IndexedColor(240)},
		{termenv.Ascii, nil},
	} {
		lipgloss.SetColorProfile(tc.profile)
		in := textinput.New()
		in.Placeholder = "type"
		in.Prompt = ""
		in.Width = 12
		_ = in.Cursor.SetMode(cursor.CursorHide)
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
