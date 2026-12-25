package tui

import "slices"

// stepTab shows the next (d = 1) or previous (d = -1) tab of the current
// tenant, the host list between the last and the first.
func (m *model) stepTab(d int) {
	order := []int{0}
	for _, t := range m.tenantTabs() {
		order = append(order, m.tabIndex(t))
	}
	pos := max(0, slices.Index(order, m.active))
	m.switchTab(order[(pos+d+len(order))%len(order)])
}

// nextTabNum is the lowest number ≥ 1 not used by a live tab of tenant.
func (m *model) nextTabNum(tenant string) int {
	used := make(map[int]bool, len(m.tabs))
	for _, t := range tabsOf(m.tabs, tenant) {
		used[t.num] = true
	}
	for n := 1; ; n++ {
		if !used[n] {
			return n
		}
	}
}

// insertTab adds t keeping the tabs of each tenant ordered by num, fixing
// up m.active and m.last when the insertion shifts the tab they point at.
func (m *model) insertTab(t *tab) {
	pos := len(m.tabs)
	for i, x := range m.tabs {
		if x.tenant == t.tenant && x.num > t.num {
			pos = i
			break
		}
	}
	m.tabs = append(m.tabs, nil)
	copy(m.tabs[pos+1:], m.tabs[pos:])
	m.tabs[pos] = t
	if pos < m.active {
		m.active++
	}
	if pos < m.last {
		m.last++
	}
}

func (m *model) lastSeenTab() int {
	for _, t := range slices.Backward(m.seen) {
		if t.tenant == m.tenant {
			return m.tabIndex(t)
		}
	}
	return 0
}

// afterClose is the tab to show when the active tab has been closed (pos is
// where it was in m.tabs): its neighbour of the current tenant, the one on
// the right first, or with close_to_last the tab of the current tenant
// shown before it; 0 (the host list) when the tenant has no tabs left.
func (m *model) afterClose(pos int) int {
	if m.toLast {
		if i := m.lastSeenTab(); i > 0 {
			return i
		}
	}
	for i := pos; i < len(m.tabs); i++ {
		if m.tabs[i].tenant == m.tenant {
			return i + 1
		}
	}
	for i := pos - 1; i >= 0; i-- {
		if m.tabs[i].tenant == m.tenant {
			return i + 1
		}
	}
	return 0
}

func (m *model) dropTab(t *tab) {
	i := m.tabIndex(t)
	if i < 0 {
		return
	}
	m.tabs = slices.Delete(m.tabs, i-1, i)
	if m.picking != nil && m.picking.t == t {
		m.cancelPick()
	}
	m.seen = slices.DeleteFunc(m.seen, func(x *tab) bool { return x == t })
	switch {
	case m.last == i:
		m.last = 0 // the tab before it may be another tenant's
	case m.last > i:
		m.last--
	}
	switch {
	case m.active == i:
		m.showAfterClose(i - 1)
	case m.active > i:
		m.active--
	}
	m.renumberTabs()
}

func (m *model) showAfterClose(pos int) {
	m.active = m.afterClose(pos)
	m.relayoutShown()
	m.markSeen()
	m.last = 0
	for _, x := range slices.Backward(m.seen[:max(0, len(m.seen)-1)]) {
		if x.tenant == m.tenant {
			m.last = m.tabIndex(x)
			break
		}
	}
}

// renumberTabs numbers the tabs of each tenant 1..n in their order when
// renumber_tabs is on.
func (m *model) renumberTabs() {
	if !m.renumber {
		return
	}
	n := map[string]int{}
	for _, t := range m.tabs {
		n[t.tenant]++
		t.num = n[t.tenant]
	}
}
