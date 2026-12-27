package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
)

func stBlock(bg lipgloss.TerminalColor) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(cBarText).Background(bg)
}

func keyHints(s string) string {
	parts := strings.Split(s, " · ")
	for i, p := range parts {
		k, rest, ok := strings.Cut(p, " ")
		if !ok {
			parts[i] = stDim.Render(p)
			continue
		}
		parts[i] = stKey.Render(k) + stDim.Render(" "+rest)
	}
	return strings.Join(parts, stBorder.Render(" · "))
}

// Keep one row below the frame when the full list fits without it.
func (m *model) frameHeight() int {
	h := m.h
	if m.hasTabs() {
		h--
	}
	if h > 9 {
		h--
	}
	return h
}

func (m *model) frameTooSmall() bool {
	return m.sized && (m.tab() == nil || m.ov != nil) && (m.w < 18 || m.frameHeight() < 7)
}

func (m *model) overlayHeight() int { return max(4, m.frameHeight()-3) }

func (m *model) listHeight() int { return max(1, m.frameHeight()-8) }

func (m *model) listRules() bool { return m.frameHeight() >= 9 }

func ago(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// openHostNames are the hosts of the current tenant with a live (not yet
// exited) session pane in any tab.
func (m *model) openHostNames() map[string]bool {
	open := map[string]bool{}
	for _, p := range m.allPanes() {
		if !p.done && p.s.Tenant() == m.tenant && p.s.Host != "" {
			open[p.s.Host] = true
		}
	}
	return open
}

// usedCell renders the USED column: "open" for a host with a live session,
// otherwise how long ago its last session ended.
func usedCell(isOpen bool, lastUsed time.Time) string {
	if isOpen {
		return stMark.Render(fmt.Sprintf("%8s", "open"))
	}
	return fmt.Sprintf("%8s", ago(lastUsed))
}

func pad(s string, w int) string {
	s = ansi.Truncate(s, w, "…")
	if n := lipgloss.Width(s); n < w {
		s += strings.Repeat(" ", w-n)
	}
	return s
}

// frame draws the box: title on the top border, hints on the bottom one.
func frame(w int, title, right string, body []string, hints string) string {
	inner := max(10, w-4)
	if lipgloss.Width(title)+lipgloss.Width(right)+6 > w {
		right = ""
		title = ansi.Truncate(title, inner, "…")
	}
	top := stBorder.Render("┌ ") + title + " "
	if right != "" {
		right = " " + stDim.Render(right) + stBorder.Render(" ┐")
	} else {
		right = stBorder.Render("┐")
	}
	fill := w - lipgloss.Width(top) - lipgloss.Width(right)
	side := stBorder.Render("│")
	var b strings.Builder
	b.WriteString(top + stBorder.Render(strings.Repeat("─", max(0, fill))) + right + "\n")
	for _, l := range body {
		b.WriteString(side + " " + pad(l, inner) + " " + side + "\n")
	}
	hints = ansi.Truncate(keyHints(hints), w-4, "…")
	bottom := stBorder.Render("└ ") + hints + " "
	b.WriteString(bottom + stBorder.Render(strings.Repeat("─", max(0, w-lipgloss.Width(bottom)-1))+"┘"))
	return b.String()
}

func (m *model) View() string {
	if m.hold != nil {
		return m.hold.frame
	}
	v := m.view()
	// Bubble Tea erases from the final cell when a frame gets shorter.
	// With autowrap off, that cell is the corner of a full-width border.
	if m.tab() == nil || m.ov != nil {
		if strings.Count(v, "\n")+1 < m.h {
			v += "\n"
		} else if !m.frameTooSmall() {
			v += borderMark
		}
	}
	m.frame = withCursor(v)
	return m.frame
}

func (m *model) view() string {
	if m.frameTooSmall() {
		return ansi.Truncate("Enlarge window", m.w, "")
	}
	if !m.hasTabs() {
		return m.listView()
	}
	if t := m.tab(); t != nil && m.ov == nil {
		return m.tabBar() + "\n" + strings.Join(m.render(t), "\n")
	}
	return m.tabBar() + "\n" + m.listView()
}

func (m *model) listView() string {
	w := max(18, m.w)
	inner := w - 4
	title := stTitle.Render("sx") + stDim.Render(" · tenant: ") + stMark.Render(m.tenant)
	if mark := m.shareMark(); mark != "" && !m.hasTabs() {
		title += " " + mark
	}
	var body []string
	if m.ov != nil {
		h := m.overlayHeight()
		ov := m.ov.view(inner, h)
		for len(ov) < h {
			ov = append(ov, "")
		}
		body = append(body, ov[:h]...)
		body = append(body, m.statusLine())
		return frame(w, title+stDim.Render(" · ")+stTitle.Render(m.ov.title()), "", body, m.ov.hints())
	}
	setInputWidth(&m.filter, inner-lipgloss.Width(m.filter.Prompt)-1)
	rule := stBorder.Render(strings.Repeat("─", inner))
	body = append(body, inputView(m.filter))
	rules := m.listRules()
	if rules {
		body = append(body, rule)
	}
	body, list := m.appendHostRows(body, inner)
	connects := m.searchConnects()
	if len(m.all) == 0 && m.filter.Value() == "" {
		body[list] = stDim.Render(m.emptyListHint())
	} else if len(m.shown) == 0 && !connects {
		body[list] = stDim.Render("  no match")
	} else if len(m.shown) == 0 {
		body[list] = stDim.Render("  no match: enter connects to \"" + strings.Fields(m.filter.Value())[0] + "\"")
	}
	if c := m.searchCompletion(); len(c.matches) > 0 {
		body[list] = stMark.Render("  "+strings.Join(c.matches, "  ")) + stDim.Render("  · tab complete")
	}
	if rules {
		body = append(body, rule)
	}
	body = append(body, m.detail(), m.statusLine())
	right := fmt.Sprintf("%d hosts", len(m.all))
	if len(m.all) == 1 {
		right = "1 host"
	}
	if len(m.shown) != len(m.all) {
		right = fmt.Sprintf("%d/%d hosts", len(m.shown), len(m.all))
	}
	hints := "enter connect · / search · space mark"
	if m.filter.Value() != "" {
		hints += " · esc clear"
	} else if m.lastSeenTab() > 0 {
		hints += " · esc last tab"
	}
	hints += " · ^q quit · f1 help · ^a add · ^e edit · ^t tenants"
	if len(m.shown) == 0 && m.filter.Value() != "" {
		hints = "/ search · esc clear · ^q quit"
	}
	if n := len(m.marked); n > 0 {
		right = fmt.Sprintf("%d marked · ", n) + right
		hints = fmt.Sprintf("enter open %d in panes · space mark · %s", n, m.listEscapeHint("unmark"))
	}
	if m.picking != nil {
		title += stDim.Render(" · ") + stTitle.Render("new pane in "+m.picking.t.name)
		if len(m.marked) == 0 {
			hints = "enter open in pane · space mark several · ! local shell · " + m.listEscapeHint("back")
		}
	}
	if m.typing {
		if connects {
			hints = "enter connect · esc clear"
		} else {
			hints = "enter back to the list · ↑↓ move · esc clear"
		}
	}
	return frame(w, title, right, body, m.availableListHints(hints))
}

func (m *model) listEscapeHint(action string) string {
	if m.filter.Value() != "" {
		return "esc clear filter"
	}
	return "esc " + action
}

func (m *model) appendHostRows(body []string, inner int) ([]string, int) {
	n := m.listHeight()
	if m.cur < m.top {
		m.top = m.cur
	}
	if m.cur >= m.top+n {
		m.top = m.cur - n + 1
	}
	m.top = max(0, min(m.top, len(m.shown)-n))
	if m.nameMax == 0 {
		m.nameMax, m.addrMax = 8, 12
		for i := range m.shown {
			h := &m.shown[i]
			m.nameMax = max(m.nameMax, lipgloss.Width(h.Name))
			m.addrMax = max(m.addrMax, lipgloss.Width(app.Addr(&h.Host)))
		}
	}
	nameW, addrW := min(m.nameMax, inner/3), min(m.addrMax, inner/3)
	rest := max(0, inner-2-nameW-addrW-4-9)
	body = append(body, stHead.Render("  "+pad("NAME", nameW)+"  "+pad("ADDRESS", addrW)+"  "+pad("GROUPS", rest)+" "+fmt.Sprintf("%8s", "USED")))
	list := len(body)
	open := m.openHostNames()
	for i := m.top; i < m.top+n; i++ {
		if i >= len(m.shown) {
			body = append(body, "")
			continue
		}
		h := m.shown[i]
		row := pad(h.Name, nameW) + "  " + pad(app.Addr(&h.Host), addrW) + "  " + pad(strings.Join(h.Groups, ","), rest) + " " + usedCell(open[h.Name], h.LastUsed)
		mark := "  "
		if m.isMarked(h.Name) {
			mark = stMark.Render("● ")
		}
		switch {
		case i == m.cur && mark != "  ":
			body = append(body, stSel.Render(pad("● "+ansi.Strip(row), inner)))
		case i == m.cur:
			body = append(body, stSel.Render(pad("▸ "+ansi.Strip(row), inner)))
		default:
			body = append(body, mark+row)
		}
	}
	return body, list
}

func (m *model) detail() string {
	h := m.selected()
	if h == nil {
		return ""
	}
	port := h.Port
	if port == 0 {
		port = 22
	}
	addr := h.Host.Host + fmt.Sprintf(":%d", port)
	if h.Host.User != "" {
		addr = h.Host.User + "@" + addr
	}
	auth := h.Auth
	if auth == "" {
		auth = "key"
	}
	if h.Identity != "" {
		auth += " " + h.Identity
	}
	sep := stDim.Render(" · ")
	s := stTitle.Render(h.Name) + sep + addr
	if h.Jump != "" {
		s += sep + stDim.Render("via ") + h.Jump
	}
	if h.Preset != "" {
		s += sep + stMark.Render("@"+h.Preset)
	}
	s += sep + stDim.Render("auth ") + auth
	if h.Note != "" {
		s += sep + stDim.Render(h.Note)
	}
	return s
}

func (m *model) statusLine() string {
	if m.pasting != nil {
		return stDim.Render("reading clipboard…")
	}
	if m.status == "" || (m.ov != nil && m.statusGen <= m.ovGen) || m.noteShown() {
		return ""
	}
	if m.isErr {
		return stErr.Render(m.status)
	}
	return stOK.Render(m.status)
}
