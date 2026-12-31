package tui

import (
	"testing"

	"github.com/charmbracelet/colorprofile"
)

func TestTerminalPalette(t *testing.T) {
	t.Setenv("WT_SESSION", "")
	t.Setenv("GOOGLE_CLOUD_SHELL", "")
	t.Setenv("CLICOLOR", "")
	t.Setenv("CLICOLOR_FORCE", "")
	t.Setenv("TERM", "screen-256color")
	for _, tc := range []struct {
		program, colour, disable string
		want                     colorprofile.Profile
	}{
		{"tmux", "truecolor", "", colorprofile.TrueColor},
		{"tmux", "24bit", "", colorprofile.TrueColor},
		{"tmux", "", "", colorprofile.ANSI256},
		{"screen", "truecolor", "", colorprofile.ANSI256},
		{"tmux", "truecolor", "yes", colorprofile.Ascii},
	} {
		t.Setenv("TERM_PROGRAM", tc.program)
		t.Setenv("COLORTERM", tc.colour)
		t.Setenv("NO_COLOR", tc.disable)
		if got := terminalProfile(); got != tc.want {
			t.Errorf("program %q, color %q, NO_COLOR %q: got %v, want %v", tc.program, tc.colour, tc.disable, got, tc.want)
		}
	}
}

func TestPlainTerminalPalette(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("COLORTERM", "")
	t.Setenv("CLICOLOR_FORCE", "")
	t.Setenv("WT_SESSION", "")
	t.Setenv("GOOGLE_CLOUD_SHELL", "")
	t.Setenv("CLICOLOR", "")
	for _, term := range []string{"screen", "tmux", "dumb", "vt100", ""} {
		t.Setenv("TERM", term)
		if p := terminalProfile(); p != colorprofile.Ascii {
			t.Errorf("%s: got %v", term, p)
		}
	}
	t.Setenv("CLICOLOR_FORCE", "1")
	if terminalProfile() != colorprofile.ANSI {
		t.Fatal("missing forced colors")
	}
}
