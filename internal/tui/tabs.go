package tui

import (
	"slices"
)

// Tabs: the host list is tab 0; every logged-in ssh session gets its own
// tab with a virtual terminal. Keys go to the session of the active tab,
// except after the prefix (config.yaml prefix, default ctrl+b) which starts
// a tab command. A tab belongs to the tenant it was opened in: the tab bar,
// tab keys and numbers show the tabs of the current tenant only, the others
// keep running unseen; the tab menu lists the tabs of all tenants.

type tab struct {
	name     string
	tenant   string
	num      int // shown in the bar; stable while the tab lives, lowest free number of its tenant
	root     *node
	focus    *pane
	zoom     bool // only the focused pane is shown
	activity bool // output while the tab was not shown
}

// tab returns the active session tab, nil for the host list.
func (m *model) tab() *tab {
	if m.active > 0 && m.active <= len(m.tabs) {
		return m.tabs[m.active-1]
	}
	return nil
}

func (m *model) focusTarget() *pane {
	t := m.tab()
	if t == nil || m.ov != nil || m.blurred || t.focus == nil || t.focus.scr == nil {
		return nil
	}
	return t.focus
}

func (m *model) paneInTabs(p *pane) bool {
	for _, t := range m.tabs {
		if t.root.find(p) != nil {
			return true
		}
	}
	return false
}

func (m *model) syncFocus() {
	next := m.focusTarget()
	if next == m.focused {
		return
	}
	if m.focused != nil && m.paneInTabs(m.focused) {
		m.focused.scr.focus(false)
	}
	m.focused = next
	if next != nil {
		next.scr.focus(true)
	}
}

func (m *model) tenantTabs() []*tab {
	return tabsOf(m.tabs, m.tenant)
}

func tabsOf(tabs []*tab, tenant string) []*tab {
	var out []*tab
	for _, t := range tabs {
		if t.tenant == tenant {
			out = append(out, t)
		}
	}
	return out
}

// tabsUsing counts the tabs of tenant and those with a pane of its hosts.
func (m *model) tabsUsing(tenant string) int {
	n := 0
	for _, t := range m.tabs {
		if t.tenant == tenant || slices.ContainsFunc(t.own(), func(p *pane) bool { return p.s.Tenant() == tenant }) {
			n++
		}
	}
	return n
}

func (m *model) hasTabs() bool { return len(m.tenantTabs()) > 0 }

func (m *model) tabIndex(t *tab) int {
	for i, x := range m.tabs {
		if x == t {
			return i + 1
		}
	}
	return -1
}

func (m *model) paneOf(c *connecting) *pane {
	for _, t := range m.tabs {
		for _, p := range t.root.panes() {
			if p.c == c {
				return p
			}
		}
	}
	return nil
}

func (m *model) allPanes() []*pane {
	var out []*pane
	for _, t := range m.tabs {
		out = append(out, t.own()...)
	}
	return out
}

// switchTab makes tab i (0 = host list) active; a tab of another tenant
// enters that tenant first. The tab it leaves becomes the last one, also
// when it belongs to the tenant left.
func (m *model) switchTab(i int) {
	if i < 0 || i > len(m.tabs) || i == m.active {
		return
	}
	if i > 0 && m.picking != nil {
		m.picking = nil
		m.setStatus("", false)
	}
	prev := m.active
	if i > 0 && m.tabs[i-1].tenant != m.tenant {
		m.enterTenant(m.tabs[i-1].tenant)
	}
	m.last, m.active = prev, i
	m.relayoutShown()
	m.markSeen()
}

func (m *model) relayoutShown() {
	if t := m.tab(); t != nil && t.roams() && m.relayout(t) {
		return
	}
	m.hold = nil
}

func (m *model) markSeen() {
	t := m.tab()
	if t == nil {
		return
	}
	t.activity = false
	for _, p := range t.root.panes() {
		select {
		case p.shown <- struct{}{}:
		default:
		}
	}
	m.seen = append(slices.DeleteFunc(m.seen, func(x *tab) bool { return x == t }), t)
}

// sessionSize is the area for sessions: the whole screen below the tab bar.
func (m *model) sessionSize() (w, h int) { return m.w, max(1, m.h-1) }

// targets are the live panes that get the keys typed in the focused pane.
func (t *tab) targets() []*pane {
	if !t.focus.sync || t.isGuest(t.focus) {
		return []*pane{t.focus}
	}
	var out []*pane
	for _, q := range t.own() {
		if q.sync && !q.done {
			out = append(out, q)
		}
	}
	return out
}

func (t *tab) syncCount() int {
	n := 0
	for _, q := range t.own() {
		if q.sync {
			n++
		}
	}
	return n
}

// clearStaleSync drops a leftover multi-input mark once a tab is down to a
// single pane; multi-input needs at least two.
func (t *tab) clearStaleSync() {
	if own := t.own(); len(own) == 1 {
		own[0].sync = false
	}
}

// done: every session of the tab has exited.
func (t *tab) done() bool {
	for _, p := range t.own() {
		if !p.done {
			return false
		}
	}
	return true
}

// ok: every exited session of the tab ended successfully (t.done() first).
func (t *tab) ok() bool {
	for _, p := range t.own() {
		if !p.ok() {
			return false
		}
	}
	return true
}
