package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestFocusMarkWhileReading(t *testing.T) {
	setup(t, "lab")
	m := twoTabs(t)
	m.switchTab(1)
	tab := m.tab()
	if !tab.zoom || len(tab.targets()) != 2 {
		t.Fatal("expected zoom and two input targets")
	}
	m.startShare(tab, tab.focus)
	defer m.shareSrv.Close()
	m.ov = nil
	m.setStatus("", false)
	check := func(width int, marked bool, share string) {
		t.Helper()
		m.w = width
		bar := ansi.Strip(m.tabBar())
		if strings.Contains(bar, "≡ ⌨") != marked || !strings.Contains(bar, share) || ansi.StringWidth(bar) != width {
			t.Errorf("width %d, focused mark %v: %q", width, marked, bar)
		}
	}
	check(32, true, "◉ AI")
	if get(t, m.shares[0].sh.URL()+"screen", nil) != 200 {
		t.Fatal("read failed")
	}
	check(32, true, "◉ AI reading")
	check(24, true, "◉ AI reading")
	check(16, true, "◉ AI")
	for _, armed := range []bool{false, true} {
		m.prefix = armed
		for w := 1; w <= 40; w++ {
			m.w = w
			right := ansi.Strip(m.barRight())
			if !strings.Contains(right, "≡") || w >= 2 && !strings.Contains(right, "◉") || w >= 4 && !strings.Contains(right, "≡ ⌨") {
				t.Errorf("width %d, prefix %v: missing marks in %q", w, armed, right)
			}
			if bar := ansi.Strip(m.tabBar()); ansi.StringWidth(bar) != w {
				t.Errorf("width %d: %q", w, bar)
			}
			if at := m.tabAt(w - 1); at != -1 {
				t.Errorf("width %d: rightmost status cell selects tab %d", w, at)
			}
		}
	}
	m.prefix = false
	tab.focus.sync = false
	check(32, false, "◉ AI reading")
	if len(tab.targets()) != 1 {
		t.Fatal("unmarked focus still broadcasts")
	}
}

func TestFocusMarkWithoutShare(t *testing.T) {
	setup(t, "lab")
	m := twoTabs(t)
	m.switchTab(1)
	tab := m.tab()
	if !tab.zoom || len(tab.targets()) != 2 {
		t.Fatal("expected zoom and two input targets")
	}
	m.setStatus("no tab 9", true)
	for _, expired := range []bool{false, true} {
		if expired {
			m.noteDone = m.statusGen
		}
		for _, p := range tab.own() {
			tab.focus = p
			checkBroadcastWidths(t, m, p.sync)
		}
	}
}

func checkBroadcastWidths(t *testing.T, m *model, marked bool) {
	t.Helper()
	for w := 1; w <= 40; w++ {
		m.w = w
		right := ansi.Strip(m.barRight())
		bar := ansi.Strip(m.tabBar())
		if strings.Contains(right, "≡") != marked || strings.Contains(right, "◉") {
			t.Errorf("width %d, status %v, marked %v: %q", w, m.noteShown(), marked, right)
		}
		if marked && w >= 3 && !strings.Contains(bar, "≡ ⌨") {
			t.Errorf("width %d: missing focus mark in %q", w, bar)
		}
		if ansi.StringWidth(bar) != w {
			t.Errorf("width %d: %q", w, bar)
		}
	}
}
