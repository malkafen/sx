package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestFrameShrinkKeepsCorner(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	waitFor(t, tm, "0 hosts")
	for _, height := range []int{7, 8, 9, 10, 11} {
		tm.screen.Resize(80, height)
		tm.Send(tea.WindowSizeMsg{Width: 80, Height: height})
		waitScreen(t, tm, "bottom corner", func(s string) bool {
			rows := strings.Split(s, "\n")
			border := height - 1
			if height == 8 || height > 9 {
				if strings.TrimSpace(rows[border]) != "" {
					return false
				}
				border--
			}
			return strings.HasSuffix(rows[border], "┘")
		})
		tm.screen.Resize(110, 30)
		tm.Send(tea.WindowSizeMsg{Width: 110, Height: 30})
		waitScreen(t, tm, "restored corner", func(s string) bool { return strings.HasSuffix(strings.Split(s, "\n")[28], "┘") })
	}
}
