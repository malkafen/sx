package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
)

func (m *model) listView() string {
	w := max(18, m.w)
	inner := w - 4
	title := stTitle.Render("sx") + stDim.Render(" · tenant: ") + stMark.Render(m.tenant)
	if mark := m.shareMark(); mark != "" && !m.hasTabs() {
		title += " " + mark
	}
	if m.ov != nil {
		return m.overlayFrame(w, inner, title)
	}
	body, connects := m.listBody(inner)
	right := m.hostCount()
	hints := m.defaultListHints()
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

func (m *model) overlayFrame(w, inner int, title string) string {
	var body []string
	h := m.overlayHeight()
	ov := m.ov.view(inner, h)
	for len(ov) < h {
		ov = append(ov, "")
	}
	body = append(body, ov[:h]...)
	body = append(body, m.statusLine())
	return frame(w, title+stDim.Render(" · ")+stTitle.Render(m.ov.title()), "", body, m.ov.hints())
}

func (m *model) listBody(inner int) ([]string, bool) {
	var body []string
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
	return body, connects
}

func (m *model) hostCount() string {
	right := fmt.Sprintf("%d hosts", len(m.all))
	if len(m.all) == 1 {
		right = "1 host"
	}
	if len(m.shown) != len(m.all) {
		right = fmt.Sprintf("%d/%d hosts", len(m.shown), len(m.all))
	}
	return right
}

func (m *model) defaultListHints() string {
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
	return hints
}

func (m *model) listEscapeHint(action string) string {
	if m.filter.Value() != "" {
		return "esc clear filter"
	}
	return "esc " + action
}

func (m *model) hostColumnWidths(inner int) (name, address, groups int) {
	if m.nameMax == 0 {
		m.nameMax, m.addrMax = 8, 12
		for i := range m.shown {
			h := &m.shown[i]
			m.nameMax = max(m.nameMax, lipgloss.Width(h.Name))
			m.addrMax = max(m.addrMax, lipgloss.Width(app.Addr(&h.Host)))
		}
	}
	name, address = min(m.nameMax, inner/3), min(m.addrMax, inner/3)
	groups = max(0, inner-2-name-address-4-9)
	return name, address, groups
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
	nameW, addrW, rest := m.hostColumnWidths(inner)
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
