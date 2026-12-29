package tui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
)

// pinMark marks a pinned pane in the menu of prefix g.
const pinMark = "⚑"

// guestKey is prefix g: the choice of the pane to show in the tab or to
// hide from it. With pin set (prefix G) the chosen pane is pinned in every
// tab, or unpinned when it is pinned.
func (m *model) guestKey(pin bool) {
	t := m.tab()
	if t == nil {
		m.setSlip("guests need a session tab: open a host")
		return
	}
	m.ov = m.guestMenu(t, pin)
}

// hideGuest is x on a guest: it leaves the tab at once, no question asked,
// as its session goes on in its home tab.
func (m *model) hideGuest(t *tab, p *pane) {
	m.dropGuest(t, p)
	m.setStatus(guestName(p)+" hidden here, still in "+tabName(p.t), false)
}

func (m *model) pinnedSlip(p *pane) {
	m.setSlip(guestName(p) + " is pinned · " + m.prefixHint() + " G unpins")
}

// guestMenu lists the panes of the other tabs of all tenants as a tree;
// choosing one shows it in t, or hides it when it is a guest there. In pin
// mode (prefix G) choosing a pane pins it in every tab, or unpins it when
// it is pinned. Pinned panes of t itself are listed in their own section.
// The last item opens a local shell in a new tab and shows (or pins) it in
// t. The cursor starts at the focused guest, else at the pane last shown as
// a guest.
func (m *model) guestMenu(t *tab, pin bool) *menu {
	u := &menu{ttl: "show a pane here"}
	if pin {
		u.ttl = "pin a pane in every tab"
	}
	focused, last := -1, -1
	item := func(label string, p *pane) menuItem {
		if t.root.find(p) != nil {
			label += " ✓"
		}
		if m.isPinned(p) {
			label += "  " + pinMark
		}
		switch {
		case p == t.focus:
			focused = len(u.items)
		case p == m.guest:
			last = len(u.items)
		}
		return menuItem{label, func(m *model) tea.Cmd {
			m.chooseGuest(t, p, pin)
			return nil
		}}
	}
	m.appendGuestTree(u, t, item)
	m.appendHomePins(u, t, pin)
	u.items = append(u.items, guestShellItem(t, pin))
	u.cur = guestCursor(u, focused, last)
	return u
}

func guestCursor(u *menu, focused, last int) int {
	if focused >= 0 {
		return focused
	}
	if last >= 0 {
		return last
	}
	return u.next(-1, 1)
}

func (m *model) appendGuestTree(u *menu, t *tab, item func(string, *pane) menuItem) {
	for _, tn := range m.menuTenants() {
		var tabs []*tab
		for _, x := range tabsOf(m.tabs, tn) {
			if x != t && len(x.own()) > 0 {
				tabs = append(tabs, x)
			}
		}
		if len(tabs) == 0 {
			continue
		}
		u.items = append(u.items, menuItem{label: tn})
		for i, x := range tabs {
			appendGuestTab(u, x, i == len(tabs)-1, item)
		}
	}
}

func appendGuestTab(u *menu, x *tab, last bool, item func(string, *pane) menuItem) {
	branch, stem := "├", "│"
	if last {
		branch, stem = "└", " "
	}
	own := x.own()
	name := fmt.Sprintf("%s %d %s", branch, x.num, x.name)
	if len(own) == 1 {
		if l := own[0].label(); l != x.name {
			name += " · " + l
		}
		u.items = append(u.items, item(name, own[0]))
		return
	}
	u.items = append(u.items, menuItem{label: name})
	for j, p := range own {
		b := "├"
		if j == len(own)-1 {
			b = "└"
		}
		u.items = append(u.items, item(fmt.Sprintf("%s %s %s", stem, b, p.label()), p))
	}
}

func (m *model) appendHomePins(u *menu, t *tab, pin bool) {
	var ownPinned []*pane
	for _, p := range m.pinned {
		if p.t == t && m.alive(p) {
			ownPinned = append(ownPinned, p)
		}
	}
	if len(ownPinned) == 0 {
		return
	}
	u.items = append(u.items, menuItem{label: "pinned in every tab"})
	for i, p := range ownPinned {
		b := "├"
		if i == len(ownPinned)-1 {
			b = "└"
		}
		u.items = append(u.items, menuItem{fmt.Sprintf("%s %s  %s", b, p.label(), pinMark), func(m *model) tea.Cmd {
			if m.tab() != t || !m.alive(p) {
				return nil
			}
			if pin {
				m.unpinGuest(p)
				return nil
			}
			m.focusPinned(t, p)
			return nil
		}})
	}
}

func (m *model) chooseGuest(t *tab, p *pane, pin bool) {
	if m.tab() != t || !m.alive(p) {
		return
	}
	if pin {
		if m.isPinned(p) {
			m.unpinGuest(p)
		} else {
			m.pinGuest(p)
		}
		return
	}
	switch {
	case t.root.find(p) == nil:
		m.addGuest(t, p)
	case m.isPinned(p):
		m.focusPinned(t, p)
	default:
		m.hideGuest(t, p)
	}
}

func (m *model) focusPinned(t *tab, p *pane) {
	t.focus = p
	if t.zoom {
		m.relayout(t)
	}
	m.pinnedSlip(p)
}

func guestShellItem(t *tab, pin bool) menuItem {
	return menuItem{"+ a local shell in a new tab", func(m *model) tea.Cmd {
		if m.tab() != t {
			return nil
		}
		cmd := m.open([]app.Request{{Tenant: m.tenant, Local: true}}, nil, false)
		if m.batch != nil {
			m.batch.guestOf = t
			m.batch.pin = pin
		}
		return cmd
	}}
}
