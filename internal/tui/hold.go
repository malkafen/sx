package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// Hold: a remote program redraws its screen after a resize (SIGWINCH),
// usually by clearing it first, so the frames drawn meanwhile show the old
// picture cut to the new size, then a blank or half drawn one: the pane
// blinks. When showing a tab or changing its layout resizes live panes, the
// last frame stays on screen until they have redrawn, and the new picture
// comes in one frame. A menu whose item resizes panes stays in the held
// frame, so it goes exactly when the new picture is ready.

const (
	holdStep  = 5 * time.Millisecond
	holdQuiet = 15 * time.Millisecond  // no output for this long after the resize: redrawn
	holdIdle  = 50 * time.Millisecond  // no output at all: the program does not redraw (a shell)
	holdMax   = 200 * time.Millisecond // a program that keeps writing
)

type holdTickMsg struct{}

type hold struct {
	frame   tea.View
	started time.Time
	at      time.Time
	panes   []*pane
}

// holdFrame keeps the frame on screen until the panes ps have redrawn; a
// hold already running keeps its frame, the one on screen.
func (m *model) holdFrame(ps []*pane) {
	if m.frame.Content == "" {
		return
	}
	if m.hold != nil {
		m.hold.at, m.hold.panes = time.Now(), append(m.hold.panes, ps...)
		return
	}
	now := time.Now()
	m.hold = &hold{frame: m.frame, started: now, at: now, panes: ps}
}

// done: every pane has written since the resize and then been quiet for
// holdQuiet, or has not written for holdIdle, or holdMax has passed.
func (h *hold) done(now time.Time) bool {
	if now.Sub(h.started) >= holdMax {
		return true
	}
	for _, p := range h.panes {
		out := p.scr.lastOutput()
		switch {
		case out.Before(h.at):
			if now.Sub(h.at) < holdIdle {
				return false
			}
		case now.Sub(out) < holdQuiet:
			return false
		}
	}
	return true
}
