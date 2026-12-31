package tui

import tea "charm.land/bubbletea/v2"

const (
	liveInputFull = "pane input full, Ctrl+C to resume"
	livePasteLost = "paste skipped, Ctrl+C to resume"
)

func (m *model) pauseLivePaste() bool {
	d := m.bracket
	if d == nil {
		d = m.pasteDestination()
	}
	if d.owner != nil || d.focus == nil {
		return false
	}
	paused := false
	for _, p := range d.targets {
		if !p.done && p.scr != nil {
			p.scr.mu.Lock()
			p.scr.inputPaused = true
			p.scr.mu.Unlock()
			paused = true
		}
	}
	return paused
}

func liveInterrupt(msg tea.Msg) bool {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return false
	}
	if k.Text != "" {
		return k.Text == "\x03" && k.Mod&tea.ModAlt == 0
	}
	key := terminalKey(k)
	return key.Code == 'c' && key.Mod == tea.ModCtrl
}

func (m *model) liveInput(t *tab, msg tea.Msg) {
	ok := true
	for _, p := range t.targets() {
		if !p.scr.key(msg) {
			ok = false
		}
	}
	warning := m.status == liveInputFull || m.status == livePasteLost
	if !ok && (!warning || m.noteDone >= m.statusGen) {
		m.setStatus(liveInputFull, true)
	} else if ok && warning {
		m.setStatus("", false)
	}
}
