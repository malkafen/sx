package tui

import (
	"slices"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// shareInfo shows how to hand a share to the agent.
type shareInfo struct {
	a   *agentShare
	top int
}

func (s *shareInfo) title() string { return "agent access" }

// agentText is what the person gives the agent.
func (s *shareInfo) agentText() string {
	return "Read-only view of my terminal in sx (" + s.a.what() + "): I type, you watch. Start with:\n" + s.a.sh.Curl()
}

func (s *shareInfo) update(m *model, msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	key := qwerty(k).String()
	switch key {
	case "enter", "c", "y":
		return s.copyInstructions(m)
	case "p":
		m.pauseShare(s.a, !s.a.paused)
	case "s":
		m.close(s)
		m.stopShare(s.a, "")
		return tea.EnableMouseCellMotion
	case "esc", "q", "ctrl+c":
		m.close(s)
		return tea.EnableMouseCellMotion
	default:
		s.scroll(m, key)
	}
	return nil
}

func (s *shareInfo) scroll(m *model, key string) {
	switch key {
	case "up", "k", "ctrl+k":
		s.top = max(0, s.top-1)
	case "down", "j", "ctrl+j":
		s.top++
	case "pgup":
		s.top = max(0, s.top-max(1, m.overlayHeight()))
	case "pgdown":
		s.top += max(1, m.overlayHeight())
	case "home", "g":
		s.top = 0
	case "end", "G":
		s.top = 1 << 30
	}
}

func (s *shareInfo) copyInstructions(m *model) tea.Cmd {
	m.close(s)
	if !slices.Contains(m.shares, s.a) {
		return tea.EnableMouseCellMotion
	}
	at, text := clipSeq.Add(1), s.agentText()
	cp := func() tea.Msg {
		ok, err := copyNewer(at, text)
		return applyMsg(func(m *model) tea.Cmd {
			switch {
			case err != nil:
				m.setStatus("copy failed: "+err.Error(), true)
			case ok:
				m.setStatus("copied: give it to the agent", false)
			}
			return nil
		})
	}
	return tea.Batch(cp, tea.EnableMouseCellMotion)
}

func (s *shareInfo) view(w, h int) []string {
	a := s.a
	state := ""
	if a.paused {
		state = stErr.Render("  paused")
	}
	out := []string{
		"",
		stShareText.UnsetBackground().Render("◉ ") + a.what() + state,
		"",
	}
	for _, l := range wrap(a.sh.Curl(), w-4) {
		out = append(out, "  "+stKey.Render(l))
	}
	out = append(out, "")
	port := strconv.Itoa(a.sh.Port())
	if !a.sh.Loopback() {
		out = append(out, "  HTTPS, key pinned · anyone with the link reads these panes")
	}
	out = append(out,
		"  other machines  "+stKey.Render("ssh -R "+port+":127.0.0.1:"+port+" host"),
		"  or reach it directly with "+stKey.Render("share_listen 0.0.0.0:7777")+
			stDim.Render(" in config.yaml"))
	s.top = min(s.top, max(0, len(out)-h))
	for i, l := range out {
		out[i] = ansi.Truncate(l, w, "…")
	}
	return out[s.top:min(len(out), s.top+h)]
}

// wrap cuts s into lines of at most w cells.
func wrap(s string, w int) []string {
	w = max(10, w)
	var out []string
	for len(s) > w {
		out = append(out, s[:w])
		s = s[w:]
	}
	return append(out, s)
}
