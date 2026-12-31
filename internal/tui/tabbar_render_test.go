package tui

import (
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestTabPartsMatchLipGloss(t *testing.T) {
	p := mkPane("example.com", true, 0)
	defer p.scr.close()
	session := &tab{num: 123, root: &node{p: p}, focus: p}
	m := &model{tabs: []*tab{session}}
	names := []string{
		"", "host", strings.Repeat("a", 200), "界面", "e\u0301", "\u0301a", "👩‍💻🇯🇵",
		"\x1b[31mred\x1b[0m", "\x1b[", "\x1b]0;title\a", "a\tb", "a\r\nb\nc",
		"\x00\a\b\v\f\r\x7f", "\x9b31m", "\u009b31m", "\xff\xfe",
	}
	for _, name := range names {
		session.name, session.tenant, m.tenant = name, name, name
		for _, mark := range []string{"", "✓", "✗"} {
			p.done = mark != ""
			p.s.Result.Code = 0
			if mark == "✗" {
				p.s.Result.Code = 1
			}
			checkTabStates(t, m, mark)
		}
	}
}

func checkTabStates(t *testing.T, m *model, mark string) {
	t.Helper()
	for active := range 2 {
		m.active = active
		list := stTabSx
		if active == 0 {
			list = stTabOn
		}
		for _, activity := range []bool{false, true} {
			m.tabs[0].activity = activity
			want := []string{
				list.Render(" " + m.tenant + " "),
				referenceTabLabel("123", m.tabs[0].name, active == 1, mark, activity),
			}
			got := m.tabParts()
			if !slices.Equal(got, want) {
				t.Fatalf("name %q active %d mark %q activity %t: label mismatch", m.tenant, active, mark, activity)
			}
			checkTabWidths(t, got[1], want[1])
		}
	}
}

func checkTabWidths(t *testing.T, got, want string) {
	t.Helper()
	for _, width := range []int{0, 1, 3, 5, 6, 8, 12, 80, 256} {
		a, b := ansi.Truncate(got, width, "…"), ansi.Truncate(want, width, "…")
		if a != b || lipgloss.Width(a) != lipgloss.Width(b) {
			t.Fatalf("tab differs at width %d", width)
		}
	}
}

func referenceTabLabel(n, name string, active bool, mark string, activity bool) string {
	s := " " + n + " " + name
	switch {
	case mark != "":
		s += " " + mark
	case activity:
		s += " •"
	}
	s += " "
	switch {
	case active:
		return stTabOn.Render(s)
	case mark != "":
		return stBar.Foreground(uiColor(243, 8)).Render(s)
	case activity:
		return stBar.Bold(uiBold).Foreground(uiColor(179, 3)).Render(s)
	}
	return stBar.Render(s)
}
