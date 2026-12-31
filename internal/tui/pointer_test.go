package tui

import tea "charm.land/bubbletea/v2"

func altMod(alt bool) tea.KeyMod {
	if alt {
		return tea.ModAlt
	}
	return 0
}

func mouseMessage(a mouseAction, m tea.Mouse) tea.MouseMsg {
	switch a {
	case mouseMotion:
		return tea.MouseMotionMsg(m)
	case mouseRelease:
		return tea.MouseReleaseMsg(m)
	}
	if m.Button == tea.MouseWheelUp || m.Button == tea.MouseWheelDown {
		return tea.MouseWheelMsg(m)
	}
	return tea.MouseClickMsg(m)
}
