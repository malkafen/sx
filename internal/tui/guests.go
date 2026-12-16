package tui

import (
	"fmt"
	"slices"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/app"
)

// Guests: prefix g shows a pane of another tab in the current tab too, as a
// guest on its right. The pane stays in its home tab (p.t) and keeps
// working there; it may be a guest of several tabs at once. A pinned guest
// is shown in every session tab, also in new ones, until unpinned. It is
// one session with one screen, so it takes the size of the tab on screen.
// Multi-input, closing the tab, the saved layout and agent access see the
// panes of a tab's own only.

// guestShare is the part of the width the first guest of a tab takes.
const guestShare = 0.4

// pinMark marks a pinned pane in the menu of prefix g.
const pinMark = "⚑"

// isGuest: p is shown in t but lives in another tab.
func (t *tab) isGuest(p *pane) bool { return p.t != nil && p.t != t }

// own are the panes whose home is t, left to right, top to bottom.
func (t *tab) own() []*pane {
	var out []*pane
	for _, p := range t.root.panes() {
		if !t.isGuest(p) {
			out = append(out, p)
		}
	}
	return out
}

// guests are the panes of other tabs shown in t.
func (t *tab) guests() []*pane {
	var out []*pane
	for _, p := range t.root.panes() {
		if t.isGuest(p) {
			out = append(out, p)
		}
	}
	return out
}

// splitAt is the pane a new pane of t splits: the focused one, or with a
// guest focused the last own pane, so that the guests stay the right column.
func (t *tab) splitAt() *pane {
	if own := t.own(); t.isGuest(t.focus) && len(own) > 0 {
		return own[len(own)-1]
	}
	return t.focus
}

// ownTree is a copy of the tree of t without its guests, nil when no pane
// of its own is left.
func (n *node) ownTree(t *tab, parent *node) *node {
	if n == nil {
		return nil
	}
	if n.p != nil {
		if t.isGuest(n.p) {
			return nil
		}
		return &node{p: n.p, parent: parent}
	}
	c := &node{wide: n.wide, ratio: n.ratio, parent: parent}
	c.a, c.b = n.a.ownTree(t, c), n.b.ownTree(t, c)
	switch {
	case c.a == nil && c.b == nil:
		return nil
	case c.a == nil:
		c.b.parent = parent
		return c.b
	case c.b == nil:
		c.a.parent = parent
		return c.a
	}
	return c
}

// guestTabs are the tabs where p is a guest.
func (m *model) guestTabs(p *pane) []*tab {
	var out []*tab
	for _, t := range m.tabs {
		if t.isGuest(p) && t.root.find(p) != nil {
			out = append(out, t)
		}
	}
	return out
}

// roams: a pane of t has been a guest, so it may have the size of another
// tab.
func (t *tab) roams() bool {
	for _, p := range t.root.panes() {
		if p.roams {
			return true
		}
	}
	return false
}

// twofold reports whether t shows a guest or has a pane that is a guest
// elsewhere.
func (m *model) twofold(t *tab) bool {
	for _, p := range t.root.panes() {
		if m.isPinned(p) {
			continue
		}
		if t.isGuest(p) || p.roams && len(m.guestTabs(p)) > 0 {
			return true
		}
	}
	return false
}

// onScreen: p is shown in the active tab, not hidden by a zoom.
func (m *model) onScreen(p *pane) bool {
	t := m.tab()
	if t == nil {
		return false
	}
	_, ok := m.areas(t)[p]
	return ok
}

// alive: p is still shown in its home tab.
func (m *model) alive(p *pane) bool {
	return p != nil && m.tabIndex(p.t) > 0 && p.t.root.find(p) != nil
}

// insertGuest puts p into the tree of t: the first guest on the right of
// the tab, the next ones below the last guest. It leaves focus and layout
// to the caller.
func (m *model) insertGuest(t *tab, p *pane) {
	n := &node{p: p}
	if gs := t.guests(); len(gs) > 0 {
		leaf := t.root.find(gs[len(gs)-1])
		old := &node{p: leaf.p, parent: leaf}
		leaf.p = nil
		leaf.wide, leaf.ratio = false, 0.5
		leaf.a, leaf.b, n.parent = old, n, leaf
	} else {
		r := &node{wide: true, ratio: 1 - guestShare, a: t.root, b: n}
		t.root.parent, n.parent = r, r
		t.root = r
	}
	t.zoom = false
	p.roams = true
}

// addGuest shows p in t and focuses it.
func (m *model) addGuest(t *tab, p *pane) {
	if t == nil || p == nil || t == p.t || t.root == nil || t.root.find(p) != nil {
		return
	}
	m.insertGuest(t, p)
	t.focus = p
	m.guest = p
	m.relayout(t)
	select {
	case p.shown <- struct{}{}:
	default:
	}
	m.setStatus(guestName(p)+" shown here · "+m.prefixHint()+" x hides it", false)
}

// isPinned reports whether p is pinned in every session tab.
func (m *model) isPinned(p *pane) bool { return slices.Contains(m.pinned, p) }

// pinGuest shows p in every session tab but its home one and keeps it there
// in new tabs until unpinGuest.
func (m *model) pinGuest(p *pane) {
	if p == nil || m.isPinned(p) {
		return
	}
	m.pinned = append(m.pinned, p)
	cur := m.tab()
	addedHere := false
	var changed []*tab
	for _, t := range m.tabs {
		if t == p.t || t.root == nil {
			continue
		}
		added := t.root.find(p) == nil
		if added {
			m.insertGuest(t, p)
			changed = append(changed, t)
		} else if t.zoom {
			t.zoom = false
			changed = append(changed, t)
		}
		if t == cur && added {
			addedHere = true
		}
	}
	if cur != nil && cur != p.t && cur.root != nil && cur.root.find(p) != nil {
		if addedHere {
			cur.focus = p
		}
		m.guest = p
		select {
		case p.shown <- struct{}{}:
		default:
		}
		m.relayout(cur)
	} else {
		for _, t := range changed {
			m.relayout(t)
		}
		changed = nil
	}
	for _, t := range changed {
		if t != cur {
			m.relayout(t)
		}
	}
	m.setStatus(guestName(p)+" pinned in every tab · "+m.prefixHint()+" G to unpin", false)
}

// addPinnedGuests shows the pinned panes in t, a new tab, without focusing
// them.
func (m *model) addPinnedGuests(t *tab) {
	for _, pin := range m.pinned {
		if pin.t != t && t.root != nil && t.root.find(pin) == nil {
			m.insertGuest(t, pin)
		}
	}
}

// unpinGuest takes p out of every tab but its home one.
func (m *model) unpinGuest(p *pane) {
	if !m.isPinned(p) {
		return
	}
	m.pinned = slices.DeleteFunc(m.pinned, func(x *pane) bool { return x == p })
	for _, t := range m.guestTabs(p) {
		m.dropGuest(t, p)
	}
	m.setStatus(guestName(p)+" unpinned", false)
}

// dropGuest takes the guest p out of t; the pane lives on in its home tab.
func (m *model) dropGuest(t *tab, p *pane) {
	if !t.isGuest(p) || t.root.find(p) == nil {
		return
	}
	ps := t.root.panes()
	next := 0
	for i, x := range ps {
		if x == p {
			next = max(0, i-1)
		}
	}
	t.remove(p)
	if t.root == nil {
		return
	}
	if t.focus == p {
		ps = t.root.panes()
		t.focus = ps[min(next, len(ps)-1)]
	}
	t.zoom = t.zoom && t.root.p == nil
	m.relayout(t)
}

// guestKey is prefix g: the choice of the pane to show in the tab or to
// hide from it. With pin set (prefix G) the chosen pane is pinned in every
// tab, or unpinned when it is pinned.
func (m *model) guestKey(pin bool) {
	t := m.tab()
	if t == nil {
		m.setSlip("guest panes go into a session tab: open a host first")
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

// guestName is the name of the tab of p when p is its only pane (a renamed
// tab tells more than the host), else the host.
func guestName(p *pane) string {
	if len(p.t.own()) == 1 {
		return p.t.name
	}
	return p.label()
}

func tabName(t *tab) string { return fmt.Sprintf("%s %d %s", t.tenant, t.num, t.name) }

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
	cur, last := -1, -1
	item := func(label string, p *pane) menuItem {
		if t.root.find(p) != nil {
			label += " ✓"
		}
		if m.isPinned(p) {
			label += "  " + pinMark
		}
		switch {
		case p == t.focus:
			cur = len(u.items)
		case p == m.guest:
			last = len(u.items)
		}
		return menuItem{label, func(m *model) tea.Cmd {
			if m.tab() != t || !m.alive(p) {
				return nil
			}
			if pin {
				if m.isPinned(p) {
					m.unpinGuest(p)
				} else {
					m.pinGuest(p)
				}
				return nil
			}
			switch {
			case t.root.find(p) != nil:
				if m.isPinned(p) {
					t.focus = p
					if t.zoom {
						m.relayout(t)
					}
					m.setSlip(guestName(p) + " is pinned in every tab · " + m.prefixHint() + " G to unpin")
				} else {
					m.hideGuest(t, p)
				}
			default:
				m.addGuest(t, p)
			}
			return nil
		}}
	}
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
			branch, stem := "├", "│"
			if i == len(tabs)-1 {
				branch, stem = "└", " "
			}
			own := x.own()
			name := fmt.Sprintf("%s %d %s", branch, x.num, x.name)
			if len(own) == 1 {
				if l := own[0].label(); l != x.name {
					name += " · " + l
				}
				u.items = append(u.items, item(name, own[0]))
				continue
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
	}
	var ownPinned []*pane
	for _, p := range m.pinned {
		if p.t == t && m.alive(p) {
			ownPinned = append(ownPinned, p)
		}
	}
	if len(ownPinned) > 0 {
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
				t.focus = p
				if t.zoom {
					m.relayout(t)
				}
				m.setSlip(guestName(p) + " is pinned in every tab · " + m.prefixHint() + " G to unpin")
				return nil
			}})
		}
	}
	u.items = append(u.items, menuItem{"+ a local shell in a new tab", func(m *model) tea.Cmd {
		if m.tab() != t {
			return nil
		}
		cmd := m.open([]app.Request{{Tenant: m.tenant, Local: true}}, nil, false)
		if m.batch != nil {
			m.batch.guestOf = t
			m.batch.pin = pin
		}
		return cmd
	}})
	if cur < 0 {
		cur = last
	}
	if cur < 0 {
		cur = u.next(-1, 1)
	}
	u.cur = cur
	return u
}

// guestMark tells where else the focused pane is shown: its home tab on a
// guest, the tabs it is a guest of on a pane of the tab's own.
func (m *model) guestMark() string {
	t := m.tab()
	if t == nil || t.focus == nil {
		return ""
	}
	p := t.focus
	if t.isGuest(p) {
		if m.isPinned(p) {
			return " ⧉ pinned · from " + tabName(p.t)
		}
		return "⧉ from " + tabName(p.t)
	}
	if m.isPinned(p) {
		return " ⧉ pinned in every tab"
	}
	switch gs := m.guestTabs(p); len(gs) {
	case 0:
		return ""
	case 1:
		return "⧉ also in " + tabName(gs[0])
	default:
		return fmt.Sprintf("⧉ also in %d tabs", len(gs))
	}
}
