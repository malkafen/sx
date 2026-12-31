package tui

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
)

// A prompt or a connection can complete between the two paste delimiters.
type pasteDestination struct {
	owner   overlay
	tenant  string
	field   int
	typing  bool
	focus   *pane
	targets []*pane
}

func (m *model) pasteDestination() *pasteDestination {
	d := &pasteDestination{owner: m.ov, tenant: m.tenant, typing: m.typing}
	if f, ok := m.ov.(*hostForm); ok {
		d.field = f.focus
	}
	if t := m.tab(); t != nil && t.focus != nil {
		d.focus, d.targets = t.focus, t.targets()
	}
	return d
}

func (d *pasteDestination) matches(m *model) bool {
	now := m.pasteDestination()
	return d.owner == now.owner && d.tenant == now.tenant && d.typing == now.typing &&
		d.field == now.field && d.focus == now.focus && slices.Equal(d.targets, now.targets)
}

func (m *model) acceptsPaste() bool {
	if f, ok := m.ov.(*hostForm); ok && f.focus == fAuth {
		return false
	}
	return !m.away && !m.frameTooSmall() && (m.bracket == nil || m.bracket.matches(m))
}

type pasteOverflowMsg struct{}
type pasteCanceledMsg struct{}

const loginPasteLost = "paste interrupted, queued input skipped"

func (m *model) cancelPaste() {
	if m.bracket != nil {
		m.rejectLoginPaste(m.bracket.owner)
		m.bracket = nil
	}
}

func (m *model) rejectLoginPaste(owner overlay) {
	if c := m.conn; c != nil && owner == c && c.s != nil && !c.aborted {
		c.typedErr = loginPasteLost
		m.setStatus(loginPasteLost, true)
	}
}

func (m *model) pasteOverflow() {
	warning := "paste over 16 MiB skipped"
	if m.pauseLivePaste() {
		warning = livePasteLost
	}
	if c := m.conn; c != nil && m.bracket != nil && m.bracket.owner == c && c.s != nil && !c.aborted {
		c.typedErr = warning
	}
	m.bracket = nil
	m.setStatus(warning, true)
}

func (m *model) pasteText(msg tea.PasteMsg) tea.Cmd {
	// Login can complete between the body (even an empty one) and PasteEnd.
	if msg.Content == "" {
		m.bracket = nil
		return nil
	}
	if !m.acceptsPaste() {
		if m.pauseLivePaste() {
			m.setStatus(livePasteLost, true)
		}
		if m.bracket == nil {
			m.rejectLoginPaste(m.ov)
		} else {
			m.cancelPaste()
		}
		return nil
	}
	m.bracket = nil
	return m.deliverPaste(msg)
}

func (m *model) deliverPaste(msg tea.PasteMsg) tea.Cmd {
	m.border = nil
	if m.drag != nil {
		return tea.Batch(m.endDrag(), m.deliverPaste(msg))
	}
	if m.ov != nil {
		return m.ov.update(m, msg)
	}
	m.repeatTill = time.Time{}
	m.pending = ""
	if m.prefix {
		m.prefix = false
		return nil
	}
	if t := m.tab(); t != nil {
		m.pasteToPanes(t, msg)
	} else if m.typing {
		return m.updateFilter(msg)
	}
	return nil
}

func (m *model) pasteToPanes(t *tab, msg tea.PasteMsg) {
	p := t.focus
	if p == nil || p.done {
		return
	}
	if p.scr.scrollPos().on && !p.passthrough {
		return
	}
	m.liveInput(t, msg)
}
