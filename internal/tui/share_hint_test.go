package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func TestSharePauseHint(t *testing.T) {
	profile := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(profile) })
	lipgloss.SetColorProfile(termenv.ANSI256)
	setup(t, "lab")
	m := twoTabs(t)
	m.startShare(m.tab(), m.tab().focus)
	defer m.shareSrv.Close()
	info := m.ov.(*shareInfo)
	for step, paused := range []bool{false, true, false} {
		want, other, code := "p pause", "p resume", 200
		if paused {
			want, other, code = other, want, 423
		}
		if info.a.paused != paused || get(t, info.a.sh.URL()+"screen", nil) != code {
			t.Fatalf("wrong access state, want paused=%v", paused)
		}
		if view := ansi.Strip(m.View()); !strings.Contains(view, want) || strings.Contains(view, other) {
			t.Errorf("paused=%v: %q", paused, info.hints())
		}
		if step < 2 {
			m.Update(digitKey("p"))
		}
	}
}
