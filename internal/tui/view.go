package tui

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/paths"
)

func stBlock(bg color.Color) lipgloss.Style {
	return lipgloss.NewStyle().Bold(uiBold).Foreground(cBarText).Background(bg)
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
	n := ansi.StringWidth(s)
	if n > w || strings.Contains(s, "\n") {
		s = ansi.Truncate(s, w, "…")
		n = lipgloss.Width(s)
	}
	if n < w {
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

func (m *model) View() tea.View {
	if m.away && m.frame.Content != "" {
		return m.frame
	}
	if m.hold != nil {
		return m.hold.frame
	}
	v := m.view()
	if (m.tab() == nil || m.ov != nil) && strings.Count(v, "\n")+1 < m.h {
		v += "\n"
	}
	m.frame = withCursor(v)
	m.frame.AltScreen = true
	m.frame.ReportFocus = true
	if _, link := m.ov.(*shareInfo); !link {
		m.frame.MouseMode = tea.MouseModeCellMotion
	}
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

func (m *model) statusLine() string {
	if m.pasting != nil {
		return stDim.Render("reading clipboard…")
	}
	if m.status == "" || (m.ov != nil && m.statusGen <= m.ovGen) || m.noteShown() {
		return ""
	}
	if m.isErr {
		return stErr.Render(m.statusError())
	}
	return stOK.Render(m.status)
}

func (m *model) statusError() string {
	if ansi.StringWidth(m.status) > m.w-4 {
		if cause, ok := strings.CutPrefix(m.status, paths.HostsFile(m.tenant)+": "); ok {
			return "hosts.yaml: " + cause
		}
	}
	return m.status
}
