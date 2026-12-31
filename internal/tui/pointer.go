package tui

import tea "charm.land/bubbletea/v2"

type mouseAction int

const (
	mousePress mouseAction = iota
	mouseMotion
	mouseRelease
)

type pointerEvent struct {
	tea.Mouse
	Action mouseAction
}

func pointerReport(e tea.MouseMsg) pointerEvent {
	p := pointerEvent{Mouse: e.Mouse()}
	switch e.(type) {
	case tea.MouseMotionMsg:
		p.Action = mouseMotion
	case tea.MouseReleaseMsg:
		p.Action = mouseRelease
	}
	return p
}

func (e pointerEvent) wheel() bool {
	return e.Button >= tea.MouseWheelUp && e.Button <= tea.MouseWheelRight
}
