package tui

import (
	"fmt"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// statusTTL is how long an informational status or a slip stays, and any
// status takes the tab bar of a session tab; another error stays until the
// next status.
const statusTTL = 3500 * time.Millisecond

// statusExpireMsg clears the status if it is still the gen-th one.
type statusExpireMsg struct{ gen int }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer m.syncFocus()
	defer m.cancelStalePaste()
	if e, ok := msg.(statusExpireMsg); ok {
		m.expireStatus(e.gen)
		return m, nil
	}
	if cmd, ok := m.statsUpdate(msg); ok {
		return m, cmd
	}
	gen, previous := m.statusGen, m.ov
	cmd, ok := m.saveUpdate(msg)
	if !ok {
		_, cmd = m.update(msg)
	}
	if u, ok := m.ov.(*menu); ok {
		m.closeStaleMenu(u)
	}
	if c := m.statsFocus(); c != nil {
		cmd = tea.Batch(cmd, c)
	}
	if c := m.syncShares(); c != nil {
		cmd = tea.Batch(cmd, c)
	}
	m.showAsk()
	m.showOffer()
	queued := m.openWait && m.ov == nil
	if queued {
		cmd = tea.Batch(cmd, m.nextOpen())
	}
	if c := m.saveAfter(msg, queued); c != nil {
		cmd = tea.Batch(cmd, c)
	}
	m.syncOverlay(gen, previous)
	return m, m.scheduleTimers(cmd)
}

func (m *model) expireStatus(gen int) {
	m.noteDone = max(m.noteDone, gen)
	if gen == m.statusGen && (!m.isErr || m.brief) && m.picking == nil {
		m.status = ""
	}
}

func (m *model) closeStaleMenu(u *menu) {
	if u.valid != nil && !u.valid() {
		m.close(u)
		m.hold, m.down = nil, nil
	}
}

func (m *model) showOffer() {
	if m.ov == nil && m.conn == nil && len(m.offers) != 0 {
		m.ov = m.offers[0]
		m.offers = slices.Delete(m.offers, 0, 1)
	}
}

func (m *model) saveAfter(msg tea.Msg, queued bool) tea.Cmd {
	// Output alone never changes the layout, but a queued request can switch tabs.
	if _, output := msg.(paneOutputMsg); output && !queued {
		return nil
	}
	return m.saveCheck()
}

func (m *model) syncOverlay(gen int, previous overlay) {
	if previous != m.ov {
		m.down, m.clickAt = nil, time.Time{}
	}
	if previous == nil && m.ov != nil {
		m.ovGen = gen
	}
}

func (m *model) scheduleTimers(cmd tea.Cmd) tea.Cmd {
	if m.hold != nil && !m.holdTick {
		m.holdTick = true
		cmd = tea.Batch(cmd, tea.Tick(holdStep, func(time.Time) tea.Msg { return holdTickMsg{} }))
	}
	if m.status != "" && m.statusGen != m.statusTimed {
		gen := m.statusGen
		m.statusTimed = gen
		cmd = tea.Batch(cmd, tea.Tick(statusTTL, func(time.Time) tea.Msg { return statusExpireMsg{gen} }))
	}
	return cmd
}

func (m *model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.windowUpdate(msg) {
		return m, nil
	}
	if cmd, handled := m.sessionUpdate(msg); handled {
		return m, cmd
	}
	if data, ok := legacyData(msg); ok {
		return m, m.legacyText(uv.UnknownEvent(data))
	}
	switch msg := msg.(type) {
	case applyMsg:
		return m, msg(m)
	case tea.MouseMsg:
		if m.frameTooSmall() {
			return m, nil
		}
		return m, m.pointer(pointerReport(msg))
	case dragTickMsg:
		return m, m.tickDrag(msg)
	}
	return m, m.routeInput(msg)
}

func (m *model) windowUpdate(msg tea.Msg) bool {
	switch msg := msg.(type) {
	case tea.FocusMsg:
		m.blurred = false
	case tea.BlurMsg:
		m.blurred = true
	case tea.WindowSizeMsg:
		m.resizeWindow(msg)
	case holdTickMsg:
		m.tickHold()
	case tmuxMsg:
		m.via = msg.via
	case copiedMsg:
		m.copyStatus(msg)
	default:
		return false
	}
	return true
}

func (m *model) sessionUpdate(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case openMsg:
		return m.openRequest(msg.o), true
	case paneOutputMsg:
		return m.paneOutput(msg.p), true
	case connEventMsg:
		return m.connEvent(msg), true
	case connTickMsg:
		return m.tickConnection(msg), true
	case startMsg:
		return m.begin(), true
	case shareReadMsg:
		return tea.Batch(m.watchReads(), tea.Tick(readLit, func(time.Time) tea.Msg { return shareTickMsg{} })), true
	case shareTickMsg:
		return nil, true
	}
	return nil, false
}

func (m *model) resizeWindow(msg tea.WindowSizeMsg) {
	m.w, m.h, m.sized = msg.Width, msg.Height, true
	m.hold = nil // the held frame has the old geometry
	m.down, m.clickAt = nil, time.Time{}
	if m.frameTooSmall() {
		m.prefix, m.pending = false, ""
	}
	w, h := m.sessionSize()
	if m.conn != nil && m.conn.s != nil {
		m.conn.s.Resize(h, w)
	}
	for _, t := range m.tabs {
		m.resizePanes(t)
	}
}

func (m *model) tickHold() {
	m.holdTick = false
	if m.hold != nil && m.hold.done(time.Now()) {
		m.hold = nil
	}
}

func (m *model) tickConnection(msg connTickMsg) tea.Cmd {
	if m.conn != nil && m.conn == msg.c {
		return m.conn.tick()
	}
	return nil
}

func (m *model) tickDrag(msg dragTickMsg) tea.Cmd {
	if m.drag != nil && msg.gen == m.tickGen {
		return m.dragStep(true)
	}
	return nil
}

func (m *model) copyStatus(msg copiedMsg) {
	if msg.err != nil {
		m.setStatus("copy failed: "+msg.err.Error(), true)
	} else {
		status := fmt.Sprintf("copied %d characters", msg.n)
		if msg.label != "" {
			status += " from " + msg.label
		}
		m.setStatus(status, false)
	}
}

func (m *model) guardKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if m.trailingEnter(msg) {
		return nil, true
	}
	if m.pasting != nil && (m.ov != nil || !m.prefix) && (msg.String() == "enter" || msg.String() == "ctrl+s") {
		return nil, true
	}
	m.border = nil // its release was lost
	if m.frameTooSmall() {
		return m.smallFrameKey(msg), true
	}
	if m.drag != nil {
		// the release was lost, e.g. over tmux's status line
		done := m.endDrag()
		_, cmd := m.update(msg)
		return tea.Batch(done, cmd), true
	}
	return nil, false
}

func (m *model) smallFrameKey(msg tea.KeyPressMsg) tea.Cmd {
	key := qwerty(msg).String()
	switch {
	case m.ov != nil && (key == "esc" || key == "ctrl+c"):
		return m.ov.update(m, msg)
	case key == "ctrl+q":
		return m.quit()
	}
	return nil
}

func (m *model) routeInput(msg tea.Msg) tea.Cmd {
	switch e := msg.(type) {
	case tea.KeyReleaseMsg:
		return nil
	case tea.PasteStartMsg:
		m.bracket = m.pasteDestination()
		return nil
	case tea.PasteEndMsg, pasteCanceledMsg:
		m.cancelPaste()
		return nil
	case pasteOverflowMsg:
		m.pasteOverflow()
		return nil
	case tea.PasteMsg:
		return m.pasteText(e)
	case tea.KeyPressMsg:
		e = controlBase(e)
		if cmd, handled := m.guardKey(e); handled {
			return cmd
		}
		msg = e
	}
	if m.ov != nil {
		return m.ov.update(m, msg)
	}
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m.updateFilter(msg)
	}
	return m.key(k)
}
