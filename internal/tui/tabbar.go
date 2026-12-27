package tui

import (
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func (m *model) tabBar() string {
	bar, _ := m.layoutTabBar(-1)
	return bar
}

// tabAt is the index (as for switchTab, 0 = host list) of the tab whose
// label in the tab bar holds column x, or -1.
func (m *model) tabAt(x int) int {
	_, hit := m.layoutTabBar(x)
	return hit
}

func (m *model) layoutTabBar(x int) (string, int) {
	right := m.barRight()
	room := max(0, m.w-lipgloss.Width(right))
	parts := m.tabParts()
	tabs := m.tenantTabs()
	first := slices.Index(tabs, m.tab()) + 1
	first, list := tabWindow(parts, first, room)
	sep := stBar.Foreground(lipgloss.Color("240")).Render("│")
	left := list
	if first < len(parts) {
		if first > 1 || list != parts[0] {
			left += stBar.Render("…")
		} else {
			left += sep
		}
		left += strings.Join(parts[first:], sep)
	}
	end := lipgloss.Width(left)
	if end > room {
		left = ansi.Truncate(left, room, "…")
		end = lipgloss.Width(left) - 1 // the ellipsis is not a tab
	}

	hit := -1
	if x >= 0 && x < end {
		hit = m.tabBarHit(x, lipgloss.Width(list), parts[first:], tabs[first-1:])
	}
	gap := stBar.Render(strings.Repeat(" ", room-lipgloss.Width(left)))
	return left + gap + right, hit
}

func tabWindow(parts []string, first, room int) (int, string) {
	list := parts[0]
	if first > 0 {
		free := room - lipgloss.Width(parts[first]) - 1
		if first < len(parts)-1 {
			free-- // leave a cell for the right ellipsis
		}
		list = ansi.Truncate(list, max(0, free), "")
		free -= lipgloss.Width(list)
		for first > 1 {
			free -= lipgloss.Width(parts[first-1]) + 1
			if free < 0 {
				break
			}
			first--
		}
	}
	return max(1, first), list
}

func (m *model) tabBarHit(x, col int, parts []string, tabs []*tab) int {
	if x < col {
		return 0
	}
	for i := 0; i < len(parts) && x > col; i++ {
		col += 1 + lipgloss.Width(parts[i])
		if x < col {
			return m.tabIndex(tabs[i])
		}
	}
	return -1
}

// A fresh status can displace tab labels. Keep room for both marks
// even when the status has expired and the bar is narrow.
func (m *model) rightMax(share, keys string) int {
	room := max(0, m.w/2)
	if m.noteShown() {
		room = max(0, m.w-12)
	}
	if share != "" && m.broadcastFocus() {
		room = max(room, min(m.w, lipgloss.Width(share)+lipgloss.Width(keys)))
	}
	return room
}

// tabParts are the labels of the tab bar, the host list (the tenant) first.
func (m *model) tabParts() []string {
	list := stTabSx.Render(" " + m.tenant + " ")
	if m.active == 0 {
		list = stTabOn.Render(" " + m.tenant + " ")
	}
	parts := []string{list}
	for _, t := range m.tenantTabs() {
		name := m.barTabName(t)
		mark := ""
		if t.done() {
			mark = "✗"
			if t.ok() {
				mark = "✓"
			}
		}
		label := tabLabel(strconv.Itoa(t.num), name, t == m.tab(), mark, t.activity)
		if m.tabShared(t) {
			label = shareLabel(label, t == m.tab())
		}
		parts = append(parts, label)
	}
	return parts
}

func (m *model) barTabName(t *tab) string {
	name := t.name
	if t.zoom {
		name += " Z"
	}
	if t.syncCount() > 0 {
		name = "≡" + name
	}
	if m.twofold(t) {
		name = "⧉ " + name
	}
	if t.focus != nil && t.focus.passthrough && !t.focus.done {
		name = "⇣" + name
	}
	return name
}

// barRight is the right end of the tab bar: the multi-input mark of the
// focused pane, the prefix icon, scroll position or status, then the load.
// A fresh status takes the place of the load for a while.
func (m *model) barRight() string {
	scroll, passthrough := m.barPaneHints()
	room := max(0, m.w/2)
	note := m.noteShown()
	status := m.barStatus(note)
	right := m.barKeys()
	share := m.shareMark()
	if share != "" && m.broadcastFocus() {
		space := m.w - lipgloss.Width(right)
		if space < 3 {
			return m.compactMarks()
		}
		share = ansi.Truncate(share, space, "…")
	}
	limit := m.rightMax(share, right)
	suffix := ""
	if !m.prefix {
		suffix = barSuffix(scroll, passthrough, status, note)
	}
	if g := m.guestMark(); g != "" {
		space := limit - lipgloss.Width(share) - lipgloss.Width(right) - lipgloss.Width(suffix)
		if space > 0 {
			label := ansi.Truncate(" "+g, space, "…")
			right = stBar.Foreground(lipgloss.Color("110")).Render(label) + right
		}
	}
	right += suffix
	right = share + right
	if !note {
		if info := m.infoBar(room - lipgloss.Width(right) - 1); info != "" {
			right += stBar.Render(" ") + info
		}
	}
	if m.w > 0 {
		right = ansi.Truncate(right, limit, "…")
	}
	return right
}

func (m *model) barPaneHints() (scroll, passthrough string) {
	if t := m.tab(); t != nil && t.focus != nil {
		scroll = t.focus.scrollLabel()
		if t.focus.passthrough && !t.focus.done {
			passthrough = "keys → " + ansi.Truncate(t.focus.label(), 12, "…") + " · F12 back"
		}
	}
	return scroll, passthrough
}

func (m *model) barStatus(note bool) string {
	if m.status != "" && (m.active > 0 || note) {
		st := stBar.Foreground(lipgloss.Color("187"))
		if m.isErr {
			st = st.Foreground(lipgloss.Color("174"))
		}
		return st.Render(m.status + " ")
	}
	return ""
}

func (m *model) broadcastFocus() bool {
	t := m.tab()
	return t != nil && t.focus != nil && t.focus.sync && !t.isGuest(t.focus)
}

func (m *model) keyboardStyle() lipgloss.Style {
	if m.prefix {
		return stTabOn
	}
	return stBar.Foreground(lipgloss.Color("245"))
}

func (m *model) barKeys() string {
	right := m.keyboardStyle().Render(" ⌨ ")
	if m.broadcastFocus() {
		right = stBar.Foreground(lipgloss.Color("179")).Render(" ≡") + right
	}
	return right
}

func (m *model) compactMarks() string {
	marks := stBar.Foreground(lipgloss.Color("179")).Render("≡")
	if m.w >= 2 {
		marks = stShare.Render("◉") + marks
	}
	if m.w >= 4 {
		marks += m.keyboardStyle().Render(" ⌨")
	}
	return marks
}

func barSuffix(scroll, passthrough, status string, note bool) string {
	switch {
	case passthrough != "" && note:
		return status
	case passthrough != "":
		return stTabOn.Render(" "+passthrough+" ") + status
	case scroll != "":
		if status != "" {
			scroll, _, _ = strings.Cut(scroll, " · ") // without the key hints
			status = stBar.Render(" ") + status
		}
		return stTabOn.Render(" "+scroll+" ") + status
	}
	return status
}

// noteShown reports whether a fresh status takes the place of the load at
// the right end of the tab bar. In the host list an error and the pick hint
// stay in its status line, which has the room.
func (m *model) noteShown() bool {
	if m.status == "" || !m.hasTabs() || m.ov != nil || m.prefix || m.noteDone >= m.statusGen {
		return false
	}
	return m.active > 0 || (!m.isErr && m.picking == nil)
}

// tabLabel renders one entry of the tab bar; mark is "" (live), "✓" or "✗".
func tabLabel(n, name string, active bool, mark string, activity bool) string {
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
		return stBar.Foreground(lipgloss.Color("243")).Render(s)
	case activity:
		return stBar.Bold(true).Foreground(lipgloss.Color("179")).Render(s)
	}
	return stBar.Render(s)
}
