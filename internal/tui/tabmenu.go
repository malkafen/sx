package tui

import (
	"fmt"
	"slices"

	tea "github.com/charmbracelet/bubbletea"
)

// tabMenu is a tree of the tabs of all tenants in alphabetical order, the
// current one marked. A tenant line shows its host list, a tab line shows
// the tab, entering its tenant.
func (m *model) tabMenu() overlay {
	u := &menu{ttl: "tabs"}
	for _, tn := range m.menuTenants() {
		tabs := tabsOf(m.tabs, tn)
		label := "  " + tn
		if tn == m.tenant {
			label = "● " + tn
			u.cur = len(u.items)
		}
		label += " · host list"
		u.items = append(u.items, menuItem{label, func(m *model) tea.Cmd {
			if tn != m.tenant {
				m.showTenant(tn)
				m.setStatus("tenant "+tn, false)
			} else {
				m.switchTab(0)
			}
			return nil
		}})
		for i, t := range tabs {
			if t == m.tab() {
				u.cur = len(u.items)
			}
			u.items = append(u.items, m.tabMenuItem(t, i == len(tabs)-1))
		}
	}
	return u
}

func (m *model) tabMenuItem(t *tab, last bool) menuItem {
	branch := "├"
	if last {
		branch = "└"
	}
	label := fmt.Sprintf("  %s %d %s", branch, t.num, t.name)
	if n := len(t.own()); n > 1 {
		label += fmt.Sprintf(" (%d panes)", n)
	}
	switch {
	case t.done() && t.ok():
		label += " ✓"
	case t.done():
		label += " ✗"
	case t.activity:
		label += " •"
	}
	if m.tabShared(t) {
		label += " ◉ AI"
	}
	return menuItem{label, func(m *model) tea.Cmd {
		if i := m.tabIndex(t); i > 0 {
			m.switchTab(i)
		}
		return nil
	}}
}

// menuTenants are the tenants of the tab menu in alphabetical order: all
// known tenants, the current one and those of the tabs.
func (m *model) menuTenants() []string {
	out := append([]string{m.tenant}, m.tenants...)
	for _, t := range m.tabs {
		out = append(out, t.tenant)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
