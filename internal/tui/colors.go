package tui

import (
	"image/color"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

// Only the interface follows the outer terminal's palette. Pane content
// already carries the remote program's indexed or RGB colors.
func terminalProfile() colorprofile.Profile {
	force := os.Getenv("CLICOLOR_FORCE")
	forced := force != "" && force != "0"
	if os.Getenv("NO_COLOR") != "" || os.Getenv("CLICOLOR") == "0" && !forced {
		return colorprofile.Ascii
	}
	p := terminalPalette(os.Getenv("TERM"))
	if p == colorprofile.Ascii && forced {
		return colorprofile.ANSI
	}
	return p
}

func terminalPalette(term string) colorprofile.Profile {
	switch strings.ToLower(os.Getenv("COLORTERM")) {
	case "truecolor", "24bit":
		// tmux can advertise RGB even when it uses a screen TERM.
		if strings.HasPrefix(term, "screen") && os.Getenv("TERM_PROGRAM") != "tmux" {
			return colorprofile.ANSI256
		}
		return colorprofile.TrueColor
	case "yes", "true":
		return colorprofile.ANSI256
	}
	switch term {
	case "dumb", "screen", "tmux", "", "vt100":
		return colorprofile.Ascii
	}
	return colorprofile.Env(os.Environ())
}

var uiBold = profile != colorprofile.Ascii

func uiColor(index, basic uint8) color.Color {
	return paletteColor(profile, index, basic)
}

func paletteColor(p colorprofile.Profile, index, basic uint8) color.Color {
	switch p {
	case colorprofile.ANSI:
		return ansi.BasicColor(basic)
	case colorprofile.Ascii:
		return lipgloss.NoColor{}
	default:
		return ansi.IndexedColor(index)
	}
}

func borderStyles(p colorprofile.Profile) (lipgloss.Style, lipgloss.Style, lipgloss.Style) {
	style := lipgloss.NewStyle()
	return style.Foreground(paletteColor(p, 240, 8)),
		style.Foreground(paletteColor(p, 114, 10)),
		style.Foreground(shareColor(p))
}

func shareColor(p colorprofile.Profile) color.Color {
	return lipgloss.Complete(p)(lipgloss.Color("1"), lipgloss.Color("167"), lipgloss.Color("#d75f5f"))
}
